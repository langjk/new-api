package controller

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelBalanceDiagnosticsVisibleOnlyToRoot(t *testing.T) {
	setupChannelGapsTest(t)
	registerChannelGapsPlugin(t, "balance-privacy", balancePluginSource)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/balance":
			if r.Header.Get("X-Key") == "sk-ok" {
				_, _ = w.Write([]byte(`{"amount":23.5,"currency":"USD"}`))
			} else {
				_, _ = w.Write([]byte(`{"error":"mang-private-name credential-fragment"}`))
			}
		case "/api/usage/token/":
			_, _ = w.Write([]byte(`{"success":false,"message":"mang-private-name credential-fragment"}`))
		case "/raw":
			_, _ = w.Write([]byte(`{"account":"mang-private-name","credential":"credential-fragment"}`))
		case "/credit":
			_, _ = w.Write([]byte(`{"object":"credit_summary","total_available":23.5}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	pluginFailed := insertPluginChannel(t, "balance-privacy", upstream.URL, "sk-error", false)
	pluginPartial := insertPluginChannel(t, "balance-privacy", upstream.URL, "sk-ok\nsk-error", true)
	builtinFailed := &model.Channel{Type: constant.ChannelTypeNewAPI, BaseURL: &upstream.URL, Key: "sk-error"}
	require.NoError(t, model.DB.Create(builtinFailed).Error)
	advancedChannels := make(map[string]*model.Channel)
	for _, path := range []string{"/raw", "/credit"} {
		channel := &model.Channel{Type: constant.ChannelTypeAdvancedCustom, BaseURL: &upstream.URL, Key: "sk-test"}
		channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
			Routes: []dto.AdvancedCustomRoute{{IncomingPath: dto.AdvancedCustomBalancePath, UpstreamPath: path, Converter: "none"}},
		}})
		require.NoError(t, model.DB.Create(channel).Error)
		advancedChannels[path] = channel
	}
	fetchSetting := system_setting.GetFetchSetting()
	prevAllowPrivate := fetchSetting.AllowPrivateIp
	prevAllowedPorts := fetchSetting.AllowedPorts
	fetchSetting.AllowPrivateIp = true
	fetchSetting.AllowedPorts = nil
	t.Cleanup(func() {
		fetchSetting.AllowPrivateIp = prevAllowPrivate
		fetchSetting.AllowedPorts = prevAllowedPorts
	})
	for _, tc := range []struct {
		name         string
		channel      *model.Channel
		rootSuccess  bool
		adminSuccess bool
		balance      bool
		diagnostics  bool
	}{
		{"plugin failure", pluginFailed, false, false, false, true},
		{"plugin partial failure", pluginPartial, true, true, true, true},
		{"builtin failure", builtinFailed, false, false, false, true},
		{"unstructured response", advancedChannels["/raw"], true, false, false, true},
		{"structured balance", advancedChannels["/credit"], true, true, true, false},
	} {
		for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
			t.Run(fmt.Sprintf("%s/role_%d", tc.name, role), func(t *testing.T) {
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Set("role", role)
				ctx.Params = gin.Params{idParam(tc.channel.Id)}
				ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/update_balance", nil)
				UpdateChannelBalance(ctx)
				body := recorder.Body.String()
				var response struct {
					Success bool                        `json:"success"`
					Balance *float64                    `json:"balance"`
					Detail  *model.ChannelBalanceDetail `json:"balance_detail"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				if role < common.RoleRootUser {
					assert.Equal(t, tc.adminSuccess, response.Success, body)
					assert.NotContains(t, body, "credential-fragment")
					assert.NotContains(t, body, "mang-private-name")
					assert.NotContains(t, body, "raw_response")
					if tc.diagnostics {
						assert.Contains(t, body, "Failed to query balance")
					}
				} else {
					assert.Equal(t, tc.rootSuccess, response.Success, body)
					if tc.diagnostics {
						assert.Contains(t, body, "credential-fragment")
						assert.Contains(t, body, "mang-private-name")
					}
				}
				if tc.balance {
					require.NotNil(t, response.Balance)
					assert.Equal(t, 23.5, *response.Balance)
					require.NotNil(t, response.Detail)
					assert.Equal(t, "USD", response.Detail.Currency)
				}
			})
		}
	}
	stored := storedGapsChannel(t, pluginPartial.Id).GetBalanceDetail()
	require.NotNil(t, stored)
	assert.Contains(t, stored.Keys["1"].Error, "credential-fragment", "response redaction must preserve stored diagnostics")
}

func TestGetDeepSeekBalanceUSD(t *testing.T) {
	tests := []struct {
		name            string
		responseJSON    string
		usdExchangeRate float64
		want            float64
		wantErrContains string
	}{
		{
			name:            "prefers USD when USD precedes CNY",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"12.50"},{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			want:            12.5,
		},
		{
			name:            "prefers USD when CNY precedes USD",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"},{"currency":"USD","total_balance":"12.50"}]}`,
			usdExchangeRate: 7.3,
			want:            12.5,
		},
		{
			name:            "converts CNY when USD is absent",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			want:            10,
		},
		{
			name:            "converts CNY when USD balance is zero",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"0.00"},{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			want:            10,
		},
		{
			name:            "converts CNY when zero USD follows CNY",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"},{"currency":"USD","total_balance":"0.00"}]}`,
			usdExchangeRate: 7.3,
			want:            10,
		},
		{
			name:            "returns zero when USD balance is zero and CNY is absent",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"0.00"}]}`,
			usdExchangeRate: 7.3,
			want:            0,
		},
		{
			name:            "returns error when USD and CNY are absent",
			responseJSON:    `{"balance_infos":[{"currency":"EUR","total_balance":"10.00"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "currency USD or CNY not found",
		},
		{
			name:            "returns USD parse error instead of falling back to CNY",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"invalid"},{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "invalid syntax",
		},
		{
			name:            "rejects NaN USD balance",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"NaN"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "USD balance must be finite",
		},
		{
			name:            "rejects negative USD balance",
			responseJSON:    `{"balance_infos":[{"currency":"USD","total_balance":"-1.00"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "USD balance must be non-negative",
		},
		{
			name:            "rejects positive infinity CNY balance",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"+Inf"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "CNY balance must be finite",
		},
		{
			name:            "rejects negative CNY balance",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"-7.30"}]}`,
			usdExchangeRate: 7.3,
			wantErrContains: "CNY balance must be non-negative",
		},
		{
			name:            "returns error for non-positive CNY exchange rate",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: 0,
			wantErrContains: "USD exchange rate must be greater than zero",
		},
		{
			name:            "rejects NaN CNY exchange rate",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: math.NaN(),
			wantErrContains: "USD exchange rate must be finite",
		},
		{
			name:            "rejects positive infinity CNY exchange rate",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"73.00"}]}`,
			usdExchangeRate: math.Inf(1),
			wantErrContains: "USD exchange rate must be finite",
		},
		{
			name:            "rejects CNY conversion overflow",
			responseJSON:    `{"balance_infos":[{"currency":"CNY","total_balance":"1.7976931348623157e+308"}]}`,
			usdExchangeRate: math.SmallestNonzeroFloat64,
			wantErrContains: "converted USD balance must be finite",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var response DeepSeekUsageResponse
			require.NoError(t, common.Unmarshal([]byte(test.responseJSON), &response))

			balance, err := getDeepSeekBalanceUSD(response, test.usdExchangeRate)
			if test.wantErrContains != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), test.wantErrContains)
				return
			}

			require.NoError(t, err)
			assert.InDelta(t, test.want, balance, 1e-12)
		})
	}
}

func TestUpdateChannelNewAPIBalanceUsesTheSmallerRemainingQuota(t *testing.T) {
	for _, tc := range []struct {
		name    string
		usage   string
		want    float64
		wantErr string
	}{
		{name: "user quota below the key quota", usage: `{"code":true,"data":{"total_available":2000000,"unlimited_quota":false,"user_quota":{"total_available":500000}}}`, want: 0.5},
		{name: "key quota below the user quota", usage: `{"code":true,"data":{"total_available":500000,"unlimited_quota":false,"user_quota":{"total_available":2000000}}}`, want: 0.5},
		{name: "unlimited key uses the user quota", usage: `{"code":true,"data":{"total_available":0,"unlimited_quota":true,"user_quota":{"total_available":3000000}}}`, want: 3},
		{name: "key quota alone without user quota", usage: `{"code":true,"data":{"total_available":1500000,"unlimited_quota":false}}`, want: 1.5},
		{name: "unlimited key without user quota", usage: `{"code":true,"data":{"total_available":0,"unlimited_quota":true}}`, wantErr: "Allow querying user quota"},
		{name: "upstream rejects the key", usage: `{"success":false,"message":"invalid token"}`, wantErr: "invalid token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupSub2APIBalanceTest(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/usage/token/":
					assert.Equal(t, "Bearer sk-upstream", r.Header.Get("Authorization"))
					_, _ = w.Write([]byte(tc.usage))
				case "/api/status":
					assert.Empty(t, r.Header.Get("Authorization"), "the key is not sent to the public status endpoint")
					_, _ = w.Write([]byte(`{"success":true,"data":{"quota_per_unit":1000000}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			baseURL := server.URL + "/"
			channel := &model.Channel{Type: constant.ChannelTypeNewAPI, BaseURL: &baseURL, Key: "sk-upstream", Name: "new-api-upstream"}
			require.NoError(t, model.DB.Create(channel).Error)

			result, err := updateChannelBalance(channel)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.want, result.Balance, 1e-9)
			assert.InDelta(t, tc.want, channel.Balance, 1e-9)
		})
	}
}
