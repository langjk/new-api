package dispatcher

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"golang.org/x/net/proxy"
)

type CreateResult struct {
	OK           bool
	RemoteID     *int
	Message      string
	Retryable    bool
	Uncertain    bool
	HTTPStatus   int
	LatencyMs    int64
	ResponseBody any
}

type GatewaySummaryFetch struct {
	HTTPStatus int            `json:"http_status,omitempty"`
	OK         bool           `json:"ok"`
	Pending    bool           `json:"pending"`
	LatencyMs  int64          `json:"latency_ms,omitempty"`
	Error      string         `json:"error,omitempty"`
	Item       map[string]any `json:"item,omitempty"`
	Raw        any            `json:"raw,omitempty"`
}

type ChannelStats struct {
	UsedQuota         *int64
	Status            *int
	RawStatus         *int
	BanReason         *string
	RawBanReason      *string
	BanTime           *int64
	RawBanTime        *int64
	UsageFinal        bool
	UsageSnapshotMs   *int64
	ActivationPending bool
	Name              string
	Group             string
	FetchedAtMs       int64
	LatencyMs         int64
	RemoteMessage     string
	RawChannel        map[string]any
	GatewaySummary    *GatewaySummaryFetch
}

type ChannelStatsFetch struct {
	Stats        *ChannelStats
	NotFound     bool
	Error        string
	HTTPStatus   int
	RetryAfter   string
	FetchedAtMs  int64
	LatencyMs    int64
	ResponseBody any
}

type AzureProbeResult struct {
	Status  *int
	Region  string
	TPM     *int64
	RPM     *int64
	Tier    *int
	Offer   string
	Version string
	Error   string
}

type OpenAIProbeResult struct {
	Status  *int
	TPM     *int64
	RPM     *int64
	Tier    *int
	Version string
	Error   string
}

type RemoteChannelBasic struct {
	ID                int     `json:"id"`
	Name              string  `json:"name"`
	Type              int     `json:"type"`
	Status            int     `json:"status"`
	Group             string  `json:"group"`
	Priority          int64   `json:"priority"`
	Weight            uint    `json:"weight"`
	AutoBan           int     `json:"auto_ban"`
	UsedQuota         *int64  `json:"used_quota,omitempty"`
	BanReason         *string `json:"ban_reason,omitempty"`
	BanTime           *int64  `json:"ban_time,omitempty"`
	ActivationPending bool    `json:"activation_pending,omitempty"`
}

type RemoteChannelBasicUpdate struct {
	Name     *string `json:"name,omitempty"`
	Status   *int    `json:"status,omitempty"`
	Priority *int64  `json:"priority,omitempty"`
	Weight   *uint   `json:"weight,omitempty"`
	AutoBan  *int    `json:"auto_ban,omitempty"`
}

type DownstreamHourlyRow struct {
	CreatedAt int64  `json:"created_at"`
	ModelName string `json:"model_name"`
	Quota     int64  `json:"quota"`
	TokenUsed int64  `json:"token_used"`
	Count     int64  `json:"count"`
}

type DownstreamClient struct {
	baseURL        string
	authMode       string
	token          string
	userID         string
	sendUserHeader bool
	gatewaySummary bool
	supplierQuota  bool
	httpClient     *http.Client

	usageMu          sync.Mutex
	usageNextRequest time.Time
	lastUsageWarning string
}

type ssrfContextDialerAdapter struct {
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (a ssrfContextDialerAdapter) Dial(network, addr string) (net.Conn, error) {
	return a.dialContext(context.Background(), network, addr)
}

func (a ssrfContextDialerAdapter) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return a.dialContext(ctx, network, addr)
}

func buildHTTPClient(proxyRaw string, timeout time.Duration, allowRedirect bool) (*http.Client, error) {
	baseDialer := (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport := &http.Transport{
		DialContext:           service.WrapSSRFCheckDialer(baseDialer, false),
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
	}
	if strings.TrimSpace(proxyRaw) != "" {
		parsed, err := url.Parse(strings.TrimSpace(proxyRaw))
		if err != nil {
			return nil, newDispatchError("代理 URL 无效")
		}
		switch parsed.Scheme {
		case "http", "https":
			transport.Proxy = http.ProxyURL(parsed)
			transport.DialContext = service.WrapSSRFCheckDialer(baseDialer, true)
		case "socks5", "socks5h":
			var auth *proxy.Auth
			if parsed.User != nil {
				pwd, _ := parsed.User.Password()
				auth = &proxy.Auth{User: parsed.User.Username(), Password: pwd}
			}
			forwardDialer := ssrfContextDialerAdapter{
				dialContext: service.WrapSSRFCheckDialer(baseDialer, true),
			}
			dialer, err := proxy.SOCKS5("tcp", parsed.Host, auth, forwardDialer)
			if err != nil {
				return nil, newDispatchError("代理初始化失败")
			}
			if ctxDialer, ok := dialer.(proxy.ContextDialer); ok {
				transport.DialContext = ctxDialer.DialContext
			} else {
				transport.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
					return dialer.Dial(network, addr)
				}
			}
		default:
			return nil, newDispatchError("不支持的代理协议")
		}
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}
	if !allowRedirect {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return client, nil
}

func NewDownstreamClient(ds model.DispatchDownstreamConfig) (*DownstreamClient, error) {
	if ds.AuthMode != "token" && ds.AuthMode != "bearer" && ds.AuthMode != "cookie" {
		return nil, newDispatchError("未知鉴权模式：" + ds.AuthMode)
	}
	httpClient, err := buildHTTPClient(ds.Proxy, 60*time.Second, false)
	if err != nil {
		return nil, err
	}
	isMan := ds.Name == "man"
	return &DownstreamClient{
		baseURL:        strings.TrimRight(ds.BaseURL, "/"),
		authMode:       ds.AuthMode,
		token:          ds.Token,
		userID:         ds.UserID,
		sendUserHeader: ds.SendUserHeader,
		gatewaySummary: isMan,
		supplierQuota:  isMan,
		httpClient:     httpClient,
	}, nil
}

func (c *DownstreamClient) Close() {
	if c != nil && c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

func (c *DownstreamClient) applyHeaders(req *http.Request) {
	switch c.authMode {
	case "token", "bearer":
		req.Header.Set("Authorization", "Bearer "+c.token)
	case "cookie":
		req.Header.Set("Cookie", "session="+c.token)
	}
	if c.userID != "" && c.sendUserHeader {
		req.Header.Set("New-API-User", c.userID)
	}
	req.Header.Set("Content-Type", "application/json")
}

func SafeFailure(err error) string {
	if err == nil {
		return ""
	}
	var de *DispatchError
	if errors.As(err, &de) {
		return de.Message
	}
	if errors.Is(err, context.Canceled) {
		return "任务已取消"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "请求超时"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "请求超时"
	}
	var tlsErr tls.RecordHeaderError
	if errors.As(err, &tlsErr) {
		return "TLS 握手或证书验证失败"
	}
	msg := err.Error()
	if strings.Contains(msg, "legacy attempt has no unique identity; manual reconciliation required") {
		return "旧派发记录缺少唯一名称，需要人工核对"
	}
	if strings.Contains(strings.ToLower(msg), "x509:") || strings.Contains(strings.ToLower(msg), "tls:") {
		return "TLS 握手或证书验证失败"
	}
	if strings.Contains(strings.ToLower(msg), "proxy") || strings.Contains(strings.ToLower(msg), "socks") {
		return "代理连接失败"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return "网络连接失败"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "HTTP 请求异常"
	}
	return "内部异常"
}

func (c *DownstreamClient) doRequest(ctx context.Context, method string, fullURL string, body []byte, timeout time.Duration) (*http.Response, []byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, fullURL, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	c.applyHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp, nil, err
	}
	if len(c.token) >= 6 && bytes.Contains(data, []byte(c.token)) {
		data = bytes.ReplaceAll(data, []byte(c.token), []byte("[REDACTED]"))
	}
	return resp, data, nil
}

func (c *DownstreamClient) usageGet(ctx context.Context, fullURL string, timeout time.Duration) (*http.Response, []byte, error) {
	if c.supplierQuota {
		c.usageMu.Lock()
		wait := time.Until(c.usageNextRequest)
		c.usageMu.Unlock()
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
	resp, data, err := c.doRequest(ctx, http.MethodGet, fullURL, nil, timeout)
	if c.supplierQuota {
		delay := 600 * time.Millisecond
		if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
			delay = 180 * time.Second
			if retryHeader := strings.TrimSpace(resp.Header.Get("Retry-After")); retryHeader != "" {
				if sec, parseErr := strconv.Atoi(retryHeader); parseErr == nil {
					delay = time.Duration(max(180, min(900, sec))) * time.Second
				}
			}
		}
		c.usageMu.Lock()
		c.usageNextRequest = time.Now().Add(delay)
		c.usageMu.Unlock()
	}
	return resp, data, err
}

func parseJSONInt(v any) (int, bool) {
	switch val := v.(type) {
	case float64:
		if math.Trunc(val) == val && val >= math.MinInt32 && val <= math.MaxInt32 {
			return int(val), true
		}
	case int:
		return val, true
	case int64:
		if val >= math.MinInt32 && val <= math.MaxInt32 {
			return int(val), true
		}
	}
	return 0, false
}

func parseJSONInt64(v any) (int64, bool) {
	switch val := v.(type) {
	case float64:
		if math.Trunc(val) == val && val >= -9007199254740991 && val <= 9007199254740991 {
			return int64(val), true
		}
	case int:
		return int64(val), true
	case int64:
		return val, true
	}
	return 0, false
}

func parseSupplierUsage(data map[string]any) (*int64, bool, *int64) {
	quotaObj, ok := data["channel_display_quota"].(map[string]any)
	if !ok {
		return nil, false, nil
	}
	status, _ := quotaObj["status"].(string)
	if status != "ready" && status != "updating" && status != "partial" {
		return nil, false, nil
	}
	start, okStart := parseJSONInt64(quotaObj["from_ms"])
	snapshot, okSnap := parseJSONInt64(quotaObj["snapshot_at_ms"])
	if !okStart || start < 0 || !okSnap || snapshot <= 0 || snapshot < start {
		return nil, false, nil
	}
	if start > 1 {
		created, okCreated := parseJSONInt64(data["created_time"])
		if !okCreated || created <= 0 || start > created*1000 {
			return nil, false, nil
		}
	}
	valStr, okVal := quotaObj["confirmed_quota"].(string)
	if !okVal || valStr == "" || len(valStr) > 19 {
		return nil, false, &snapshot
	}
	for i := range len(valStr) {
		if valStr[i] < '0' || valStr[i] > '9' {
			return nil, false, &snapshot
		}
	}
	used, err := strconv.ParseInt(valStr, 10, 64)
	if err != nil || used < 0 {
		return nil, false, &snapshot
	}
	rawPending, hasPending := quotaObj["pending_count"]
	pendingZero := !hasPending || rawPending == nil
	if !pendingZero {
		pending, okPending := parseJSONInt64(rawPending)
		pendingZero = okPending && pending == 0
	}
	final := status == "ready" && pendingZero
	return &used, final, &snapshot
}

func activationPending(data map[string]any) bool {
	sources := []map[string]any{data}
	for _, field := range []string{"setting", "channel_info", "security_gateway"} {
		switch v := data[field].(type) {
		case string:
			var parsed map[string]any
			if common.UnmarshalJsonStr(v, &parsed) == nil && parsed != nil {
				sources = append(sources, parsed)
			}
		case map[string]any:
			sources = append(sources, v)
		}
	}
	for _, src := range sources {
		actState, _ := src["activation_state"].(string)
		if actState == "security_gateway_pending" || actState == "security_gateway_updating" || actState == "security_gateway_reconfiguring" {
			return true
		}
		lc, _ := src["security_gateway_lifecycle_state"].(string)
		if lc == "" {
			lc, _ = src["lifecycle_state"].(string)
		}
		switch lc {
		case "pending_acquire", "acquiring", "acquired_pending_finalize", "pending_update", "updating", "pending_reconfigure", "reconfiguring":
			return true
		}
	}
	return false
}

func (c *DownstreamClient) FindDispatchChannel(ctx context.Context, name string, group string) (*int, error) {
	q := url.Values{}
	q.Set("keyword", name)
	if trimmedGroup := strings.TrimSpace(group); trimmedGroup != "" {
		q.Set("group", trimmedGroup)
	}
	q.Set("p", "0")
	q.Set("page_size", "100")
	resp, data, err := c.doRequest(ctx, http.MethodGet, c.baseURL+"/api/channel/search?"+q.Encode(), nil, 60*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		msg, _ := formatHTTPError(resp.StatusCode, data)
		return nil, newDispatchError(msg)
	}
	var body map[string]any
	if err := common.Unmarshal(data, &body); err != nil || body == nil {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	success, _ := body["success"].(bool)
	if !success {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	var items []any
	total := -1
	switch rawData := body["data"].(type) {
	case map[string]any:
		items, _ = rawData["items"].([]any)
		if t, ok := parseJSONInt(rawData["total"]); ok {
			total = t
		}
	case []any:
		items = rawData
	}
	if items == nil {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	if len(items) >= 100 || (total >= 0 && total > len(items)) {
		return nil, newDispatchError("查重结果不完整，无法确认渠道唯一性")
	}
	matches := make(map[int]bool)
	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		itemName, _ := item["name"].(string)
		if itemName != name {
			continue
		}
		id, okID := parseJSONInt(item["id"])
		if !okID || id <= 0 {
			continue
		}
		itemGroup, _ := item["group"].(string)
		foundGroup := false
		for part := range strings.SplitSeq(itemGroup, ",") {
			if strings.TrimSpace(part) == group {
				foundGroup = true
				break
			}
		}
		if foundGroup {
			matches[id] = true
		}
	}
	if len(matches) > 1 {
		return nil, newDispatchError("同名同组匹配到多个渠道，需要人工核对")
	}
	for id := range matches {
		v := id
		return &v, nil
	}
	return nil, nil
}

func (c *DownstreamClient) GetGroups(ctx context.Context) ([]string, error) {
	resp, data, err := c.doRequest(ctx, http.MethodGet, c.baseURL+"/api/group/", nil, 20*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		msg, _ := formatHTTPError(resp.StatusCode, data)
		return nil, newDispatchError(msg)
	}
	var body struct {
		Success *bool    `json:"success"`
		Data    []string `json:"data"`
	}
	if err := common.Unmarshal(data, &body); err != nil {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	if body.Success != nil && !*body.Success {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	out := make([]string, 0, len(body.Data))
	for _, g := range body.Data {
		if g != "" {
			out = append(out, g)
		}
	}
	return out, nil
}

func (c *DownstreamClient) TestConnection(ctx context.Context) (int, int, string) {
	start := time.Now()
	groups, err := c.GetGroups(ctx)
	latencyMs := int(time.Since(start).Milliseconds())
	if err == nil {
		return latencyMs, len(groups), ""
	}
	// Fallback to /api/channel/?p=0&page_size=1 for supplier tokens where /api/group/ is restricted.
	resp, data, fallbackErr := c.doRequest(ctx, http.MethodGet, c.baseURL+"/api/channel/?p=0&page_size=1", nil, 15*time.Second)
	latencyMs = int(time.Since(start).Milliseconds())
	if fallbackErr != nil {
		return latencyMs, 0, SafeFailure(fallbackErr)
	}
	if resp.StatusCode >= 400 {
		return latencyMs, 0, formatRawResponseError(resp.StatusCode, data)
	}
	var body map[string]any
	if common.Unmarshal(data, &body) != nil || body["success"] != true {
		return latencyMs, 0, formatRawResponseError(resp.StatusCode, data)
	}
	return latencyMs, 0, ""
}

func isNotFoundChannelMessage(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return false
	}
	return strings.Contains(lower, "record not found") ||
		strings.Contains(lower, "channel not found") ||
		strings.Contains(lower, "not found") ||
		strings.Contains(lower, "渠道不存在") ||
		strings.Contains(lower, "不存在")
}

func sanitizeRemoteMessage(raw string) string {
	cleaned := strings.Join(strings.Fields(raw), " ")
	return truncateString(cleaned, 160)
}

func formatHTTPError(statusCode int, data []byte) (string, bool) {
	return formatRawResponseError(statusCode, data), statusCode == http.StatusNotFound
}

func formatRawResponseError(statusCode int, data []byte) string {
	return formatCreationRawResponseError(statusCode, data, nil)
}

func formatCreationRawResponseError(statusCode int, data []byte, payload map[string]any) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if statusCode > 0 {
			return fmt.Sprintf("HTTP %d", statusCode)
		}
		return ""
	}
	var parsed any
	if common.Unmarshal(trimmed, &parsed) == nil && parsed != nil {
		sanitized := sanitizeDownstreamValue(parsed, "", 0)
		if payload != nil {
			sanitized = redactCreationValue(sanitized, payload, 0)
		}
		if encoded, err := common.Marshal(sanitized); err == nil {
			return truncateString(string(encoded), 2000)
		}
	}
	text := sanitizeSyncString(string(trimmed))
	if payload != nil {
		text = redactCreationSecrets(text, payload)
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" && statusCode > 0 {
		return fmt.Sprintf("HTTP %d", statusCode)
	}
	return truncateString(text, 2000)
}

func isSensitiveSyncKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	switch k {
	case "key", "keys", "api_key", "api-key", "apikey", "access_key", "secret_key", "private_key", "private_key_id",
		"secret", "client_secret", "signing_secret", "token", "access_token", "refresh_token", "id_token",
		"auth_token", "password", "passwd", "pwd", "authorization", "proxy-authorization", "cookie",
		"set-cookie", "session", "session_id", "x-api-key", "x-goog-api-key", "ocp-apim-subscription-key",
		"credentials", "service_account", "vertex_credentials", "aws_secret_access_key", "aws_access_key_id", "sk":
		return true
	}
	for _, suffix := range []string{"_secret", "_password", "_passwd", "_api_key", "_access_key", "_secret_key", "_private_key", "_token"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

func isEmbeddedJSONKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "other_info", "setting", "settings", "channel_info", "security_gateway", "model_mapping",
		"status_code_mapping", "param_override", "header_override", "azure_meta", "openai_meta",
		"dispatch_info", "channel_display_quota":
		return true
	default:
		return false
	}
}

var (
	inlineBearerRe   = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{6,}`)
	inlineURLCredsRe = regexp.MustCompile(`(?i)\b((?:https?|socks5h?)://)([^/\s@]+)@`)
)

func sanitizeSyncString(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return s
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "bearer ") {
		return "[REDACTED]"
	}
	if strings.Contains(trimmed, "://") && strings.Contains(trimmed, "@") {
		if parsed, err := url.Parse(trimmed); err == nil && parsed.User != nil && parsed.Host != "" {
			parsed.User = url.User("REDACTED")
			return parsed.String()
		}
	}
	out := inlineBearerRe.ReplaceAllString(s, "Bearer [REDACTED]")
	out = inlineURLCredsRe.ReplaceAllString(out, "${1}REDACTED@")
	return out
}

func sanitizeDownstreamValue(v any, key string, depth int) any {
	if v == nil || depth > 12 {
		return v
	}
	if isSensitiveSyncKey(key) {
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return ""
		}
		return "[REDACTED]"
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = sanitizeDownstreamValue(item, k, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = sanitizeDownstreamValue(item, "", depth+1)
		}
		return out
	case string:
		trimmed := strings.TrimSpace(val)
		if isEmbeddedJSONKey(key) && trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[') {
			var decoded any
			if common.UnmarshalJsonStr(trimmed, &decoded) == nil && decoded != nil {
				return sanitizeDownstreamValue(decoded, "", depth+1)
			}
		}
		return sanitizeSyncString(val)
	default:
		return v
	}
}

func sanitizeRawResponseBody(data []byte) any {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}
	var parsed any
	if common.Unmarshal(trimmed, &parsed) == nil && parsed != nil {
		return sanitizeDownstreamValue(parsed, "", 0)
	}
	return sanitizeSyncString(truncateString(string(trimmed), 2048))
}

func (c *DownstreamClient) GetChannelStats(ctx context.Context, channelID int) *ChannelStats {
	return c.FetchChannelStats(ctx, channelID).Stats
}

func (c *DownstreamClient) FetchChannelStats(ctx context.Context, channelID int) ChannelStatsFetch {
	started := time.Now()
	startedMs := started.UnixMilli()
	resp, data, err := c.usageGet(ctx, fmt.Sprintf("%s/api/channel/%d", c.baseURL, channelID), 20*time.Second)
	latencyMs := max(0, time.Since(started).Milliseconds())
	if err != nil || resp.StatusCode >= 400 {
		var warn string
		notFound := false
		httpStatus := 0
		retryAfter := ""
		var respBody any
		if err != nil {
			warn = SafeFailure(err)
		} else {
			httpStatus = resp.StatusCode
			retryAfter = strings.TrimSpace(resp.Header.Get("Retry-After"))
			warn, notFound = formatHTTPError(resp.StatusCode, data)
			respBody = sanitizeRawResponseBody(data)
		}
		if c.supplierQuota {
			c.usageMu.Lock()
			changed := warn != c.lastUsageWarning
			c.lastUsageWarning = warn
			c.usageMu.Unlock()
			if changed {
				common.SysLog(common.LogText("supplier usage read failed: %s", warn))
			}
		}
		return ChannelStatsFetch{
			NotFound:     notFound,
			Error:        warn,
			HTTPStatus:   httpStatus,
			RetryAfter:   retryAfter,
			FetchedAtMs:  startedMs,
			LatencyMs:    latencyMs,
			ResponseBody: respBody,
		}
	}
	httpStatus := resp.StatusCode
	retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
	var body map[string]any
	if err := common.Unmarshal(data, &body); err != nil || body == nil {
		return ChannelStatsFetch{
			Error:        formatRawResponseError(httpStatus, data),
			HTTPStatus:   httpStatus,
			RetryAfter:   retryAfter,
			FetchedAtMs:  startedMs,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeRawResponseBody(data),
		}
	}
	if ok, _ := body["success"].(bool); !ok {
		msg, _ := body["message"].(string)
		notFound := isNotFoundChannelMessage(sanitizeRemoteMessage(msg))
		return ChannelStatsFetch{
			NotFound:     notFound,
			Error:        formatRawResponseError(httpStatus, data),
			HTTPStatus:   httpStatus,
			RetryAfter:   retryAfter,
			FetchedAtMs:  startedMs,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeDownstreamValue(body, "", 0),
		}
	}
	chData, ok := body["data"].(map[string]any)
	if !ok {
		return ChannelStatsFetch{
			Error:        formatRawResponseError(httpStatus, data),
			HTTPStatus:   httpStatus,
			RetryAfter:   retryAfter,
			FetchedAtMs:  startedMs,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeDownstreamValue(body, "", 0),
		}
	}
	gotID, okID := parseJSONInt(chData["id"])
	if !okID || gotID != channelID {
		return ChannelStatsFetch{
			Error:        formatRawResponseError(httpStatus, data),
			HTTPStatus:   httpStatus,
			RetryAfter:   retryAfter,
			FetchedAtMs:  startedMs,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeDownstreamValue(body, "", 0),
		}
	}
	if c.supplierQuota {
		c.usageMu.Lock()
		c.lastUsageWarning = ""
		c.usageMu.Unlock()
	}

	usageFinal := true
	var usedQuota *int64
	var usageSnapshotMs *int64
	if c.supplierQuota {
		usedQuota, usageFinal, usageSnapshotMs = parseSupplierUsage(chData)
	} else if uq, okUQ := parseJSONInt64(chData["used_quota"]); okUQ {
		usedQuota = &uq
	}

	var status *int
	var rawStatus *int
	if st, okSt := parseJSONInt(chData["status"]); okSt {
		status = &st
		rawSt := st
		rawStatus = &rawSt
	}

	var baseReason *string
	var banTime *int64
	if oiStr, okOI := chData["other_info"].(string); okOI && strings.TrimSpace(oiStr) != "" {
		var oi map[string]any
		if common.UnmarshalJsonStr(oiStr, &oi) == nil && oi != nil {
			if r, okR := oi["status_reason"].(string); okR && r != "" {
				baseReason = &r
			}
			if t, okT := parseJSONInt64(oi["status_time"]); okT && t > 0 {
				banTime = &t
			}
		}
	}
	var rawBanReason *string
	if baseReason != nil {
		r := *baseReason
		rawBanReason = &r
	}
	var rawBanTime *int64
	if banTime != nil {
		t := *banTime
		rawBanTime = &t
	}

	var reason *string
	if status != nil && (*status == 2 || *status == 3) {
		kind := "手动禁用"
		if *status == 3 {
			kind = "自动禁用"
		}
		r := "[" + kind + "]"
		if baseReason != nil && *baseReason != "" {
			r = "[" + kind + "] " + *baseReason
		}
		reason = &r
	} else {
		reason = baseReason
	}

	pending := activationPending(chData)
	var gwSummary *GatewaySummaryFetch
	if c.gatewaySummary && status != nil && (*status == 2 || *status == 3) {
		gw := c.fetchGatewaySummary(ctx, channelID)
		gwSummary = &gw
		if !gw.OK {
			status = nil
			reason = nil
			banTime = nil
		} else {
			pending = pending || gw.Pending
		}
	}
	if pending || (status != nil && *status == 1) {
		reason = nil
		banTime = nil
	}
	name, _ := chData["name"].(string)
	group, _ := chData["group"].(string)
	remoteMsg, _ := body["message"].(string)
	rawChannel, _ := sanitizeDownstreamValue(chData, "", 0).(map[string]any)
	return ChannelStatsFetch{
		Stats: &ChannelStats{
			UsedQuota:         usedQuota,
			Status:            status,
			RawStatus:         rawStatus,
			BanReason:         reason,
			RawBanReason:      rawBanReason,
			BanTime:           banTime,
			RawBanTime:        rawBanTime,
			UsageFinal:        usageFinal,
			UsageSnapshotMs:   usageSnapshotMs,
			ActivationPending: pending,
			Name:              name,
			Group:             group,
			FetchedAtMs:       startedMs,
			LatencyMs:         latencyMs,
			RemoteMessage:     strings.TrimSpace(remoteMsg),
			RawChannel:        rawChannel,
			GatewaySummary:    gwSummary,
		},
		HTTPStatus:  httpStatus,
		RetryAfter:  retryAfter,
		FetchedAtMs: startedMs,
		LatencyMs:   latencyMs,
	}
}

func (c *DownstreamClient) fetchGatewaySummary(ctx context.Context, channelID int) GatewaySummaryFetch {
	started := time.Now()
	q := url.Values{}
	q.Set("channel_ids", strconv.Itoa(channelID))
	resp, data, err := c.usageGet(ctx, c.baseURL+"/api/channel/security_gateway/summary?"+q.Encode(), 20*time.Second)
	latencyMs := max(0, time.Since(started).Milliseconds())
	if err != nil {
		return GatewaySummaryFetch{
			LatencyMs: latencyMs,
			Error:     SafeFailure(err),
		}
	}
	result := GatewaySummaryFetch{
		HTTPStatus: resp.StatusCode,
		LatencyMs:  latencyMs,
	}
	if resp.StatusCode >= 400 {
		result.Error, _ = formatHTTPError(resp.StatusCode, data)
		result.Raw = sanitizeRawResponseBody(data)
		return result
	}
	var body map[string]any
	if err := common.Unmarshal(data, &body); err != nil || body == nil || body["success"] != true {
		result.Raw = sanitizeRawResponseBody(data)
		result.Error = formatRawResponseError(resp.StatusCode, data)
		return result
	}
	dataObj, ok := body["data"].(map[string]any)
	if !ok {
		result.Raw = sanitizeDownstreamValue(body, "", 0)
		return result
	}
	items, ok := dataObj["items"].([]any)
	if !ok {
		result.Raw = sanitizeDownstreamValue(dataObj, "", 0)
		return result
	}
	if len(items) == 0 {
		result.OK = true
		result.Raw = sanitizeDownstreamValue(dataObj, "", 0)
		return result
	}
	if len(items) != 1 {
		result.Raw = sanitizeDownstreamValue(dataObj, "", 0)
		return result
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		result.Raw = sanitizeDownstreamValue(dataObj, "", 0)
		return result
	}
	cid, okID := parseJSONInt(item["channel_id"])
	if !okID || cid != channelID {
		result.Raw = sanitizeDownstreamValue(item, "", 0)
		return result
	}
	result.Item, _ = sanitizeDownstreamValue(item, "", 0).(map[string]any)
	if item["last_status"] == "failed" || item["binding_status"] == "failed" {
		result.OK = true
		return result
	}
	if req, okReq := item["security_gateway_required"].(bool); okReq && !req {
		result.OK = true
		return result
	}
	phase, _ := item["phase"].(string)
	switch phase {
	case "creating", "replacing", "health_verifying":
		result.OK = true
		result.Pending = true
		return result
	case "ready", "active", "disabled_retained", "absent", "releasing":
		result.OK = true
		return result
	default:
		return result
	}
}

func (c *DownstreamClient) GetRemoteChannelBasic(ctx context.Context, channelID int) (*RemoteChannelBasic, bool, error) {
	fetch := c.FetchChannelStats(ctx, channelID)
	if fetch.Stats == nil {
		errMsg := strings.TrimSpace(fetch.Error)
		if errMsg == "" {
			if fetch.NotFound {
				errMsg = "下游渠道不存在"
			} else {
				errMsg = "读取下游渠道详情失败"
			}
		}
		return nil, fetch.NotFound, newDispatchError(errMsg)
	}
	stats := fetch.Stats
	raw := stats.RawChannel
	status := 0
	if stats.RawStatus != nil {
		status = *stats.RawStatus
	} else if stats.Status != nil {
		status = *stats.Status
	}
	var chType int
	var priority int64
	var weight uint
	autoBan := 1
	if raw != nil {
		if v, ok := parseJSONInt(raw["type"]); ok {
			chType = v
		}
		if v, ok := parseJSONInt64(raw["priority"]); ok {
			priority = v
		}
		if v, ok := parseJSONInt64(raw["weight"]); ok && v >= 0 {
			weight = uint(v)
		}
		if v, ok := parseJSONInt(raw["auto_ban"]); ok {
			autoBan = v
		}
	}
	return &RemoteChannelBasic{
		ID:                channelID,
		Name:              stats.Name,
		Type:              chType,
		Status:            status,
		Group:             stats.Group,
		Priority:          priority,
		Weight:            weight,
		AutoBan:           autoBan,
		UsedQuota:         stats.UsedQuota,
		BanReason:         stats.BanReason,
		BanTime:           stats.BanTime,
		ActivationPending: stats.ActivationPending,
	}, false, nil
}

func (c *DownstreamClient) sendChannelMutation(ctx context.Context, method string, endpoint string, channelID int, payload map[string]any, marshalErrMsg string) CreateResult {
	started := time.Now()
	raw, err := common.Marshal(payload)
	if err != nil {
		return CreateResult{OK: false, Message: marshalErrMsg, Retryable: false}
	}
	resp, data, err := c.doRequest(ctx, method, endpoint, raw, 30*time.Second)
	latencyMs := max(0, time.Since(started).Milliseconds())
	if err != nil {
		return CreateResult{OK: false, Message: SafeFailure(err), Retryable: true, LatencyMs: latencyMs}
	}
	httpStatus := resp.StatusCode
	if httpStatus >= 500 || httpStatus == http.StatusTooManyRequests {
		return CreateResult{
			OK:           false,
			Message:      formatRawResponseError(httpStatus, data),
			Retryable:    true,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeRawResponseBody(data),
		}
	}
	if httpStatus >= 300 && httpStatus < 400 {
		return CreateResult{
			OK:           false,
			Message:      formatRawResponseError(httpStatus, data),
			Retryable:    false,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeRawResponseBody(data),
		}
	}
	var body map[string]any
	if err := common.Unmarshal(data, &body); err != nil || body == nil {
		return CreateResult{
			OK:           false,
			Message:      formatRawResponseError(httpStatus, data),
			Retryable:    false,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizeRawResponseBody(data),
		}
	}
	sanitizedBody := sanitizeDownstreamValue(body, "", 0)
	if ok, _ := body["success"].(bool); ok {
		rid := channelID
		msg, _ := body["message"].(string)
		return CreateResult{
			OK:           true,
			RemoteID:     &rid,
			Message:      msg,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizedBody,
		}
	}
	retryable := httpStatus == http.StatusUnauthorized || httpStatus == http.StatusForbidden
	return CreateResult{
		OK:           false,
		Message:      formatRawResponseError(httpStatus, data),
		Retryable:    retryable,
		HTTPStatus:   httpStatus,
		LatencyMs:    latencyMs,
		ResponseBody: sanitizedBody,
	}
}

func isPutStatusUnsupported(res CreateResult) bool {
	if res.OK || (res.HTTPStatus != http.StatusOK && res.HTTPStatus != http.StatusBadRequest) {
		return false
	}
	msg := res.Message
	if m, ok := res.ResponseBody.(map[string]any); ok {
		if rawMsg, okMsg := m["message"].(string); okMsg {
			msg = rawMsg
		}
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "invalid parameters") || strings.Contains(lower, "status")
}

func (c *DownstreamClient) UpdateChannelGroup(ctx context.Context, channelID int, downstreamGroup string) CreateResult {
	payload := map[string]any{
		"id":     channelID,
		"group":  downstreamGroup,
		"groups": []string{downstreamGroup},
	}
	return c.sendChannelMutation(ctx, http.MethodPut, c.baseURL+"/api/channel/", channelID, payload, "序列化改组请求失败")
}

func (c *DownstreamClient) UpdateRemoteChannelBasic(ctx context.Context, channelID int, update RemoteChannelBasicUpdate) CreateResult {
	nonStatusPayload := map[string]any{
		"id": channelID,
	}
	if update.Name != nil {
		nonStatusPayload["name"] = *update.Name
	}
	if update.Priority != nil {
		nonStatusPayload["priority"] = *update.Priority
	}
	if update.Weight != nil {
		nonStatusPayload["weight"] = *update.Weight
	}
	if update.AutoBan != nil {
		nonStatusPayload["auto_ban"] = *update.AutoBan
	}
	if update.Status == nil {
		if len(nonStatusPayload) == 1 {
			rid := channelID
			return CreateResult{OK: true, RemoteID: &rid}
		}
		return c.sendChannelMutation(ctx, http.MethodPut, c.baseURL+"/api/channel/", channelID, nonStatusPayload, "序列化更新请求失败")
	}

	fullPayload := make(map[string]any, len(nonStatusPayload)+1)
	maps.Copy(fullPayload, nonStatusPayload)
	fullPayload["status"] = *update.Status

	res := c.sendChannelMutation(ctx, http.MethodPut, c.baseURL+"/api/channel/", channelID, fullPayload, "序列化更新请求失败")
	if res.OK || !isPutStatusUnsupported(res) {
		return res
	}

	// Newer New API downstreams split status changes out of PUT /api/channel/
	// into either POST /api/channel/:id/status or POST /api/channel/:id/lifecycle.
	statusEndpoint := fmt.Sprintf("%s/api/channel/%d/status", c.baseURL, channelID)
	statusRes := c.sendChannelMutation(ctx, http.MethodPost, statusEndpoint, channelID, map[string]any{
		"status": *update.Status,
	}, "序列化状态更新请求失败")
	if !statusRes.OK {
		if statusRes.HTTPStatus != http.StatusNotFound && statusRes.HTTPStatus != http.StatusMethodNotAllowed {
			return statusRes
		}
		var action string
		switch *update.Status {
		case common.ChannelStatusEnabled:
			action = "enable"
		case common.ChannelStatusManuallyDisabled:
			action = "disable"
		default:
			return res
		}
		lifecycleEndpoint := fmt.Sprintf("%s/api/channel/%d/lifecycle", c.baseURL, channelID)
		lifecycleRes := c.sendChannelMutation(ctx, http.MethodPost, lifecycleEndpoint, channelID, map[string]any{
			"action": action,
		}, "序列化生命周期更新请求失败")
		if !lifecycleRes.OK {
			if lifecycleRes.HTTPStatus == http.StatusNotFound || lifecycleRes.HTTPStatus == http.StatusMethodNotAllowed {
				return res
			}
			return lifecycleRes
		}
		statusRes = lifecycleRes
	}
	if len(nonStatusPayload) > 1 {
		fieldsRes := c.sendChannelMutation(ctx, http.MethodPut, c.baseURL+"/api/channel/", channelID, nonStatusPayload, "序列化更新请求失败")
		if !fieldsRes.OK {
			return fieldsRes
		}
	}
	return statusRes
}

func (c *DownstreamClient) CreateChannel(ctx context.Context, payload map[string]any, gatewayFallback bool) CreateResult {
	started := time.Now()
	raw, err := common.Marshal(payload)
	if err != nil {
		return CreateResult{OK: false, Message: "序列化创建请求失败", Retryable: false, Uncertain: false}
	}
	resp, data, err := c.doRequest(ctx, http.MethodPost, c.baseURL+"/api/channel/", raw, 60*time.Second)
	latencyMs := max(0, time.Since(started).Milliseconds())
	if err != nil {
		return CreateResult{OK: false, Message: SafeFailure(err), Retryable: true, Uncertain: true, LatencyMs: latencyMs}
	}
	httpStatus := resp.StatusCode
	if httpStatus >= 500 {
		return CreateResult{
			OK:           false,
			Message:      formatCreationRawResponseError(httpStatus, data, payload),
			Retryable:    true,
			Uncertain:    true,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: redactCreationValue(sanitizeRawResponseBody(data), payload, 0),
		}
	}
	switch httpStatus {
	case 301, 302, 307, 308, 401, 403, 429:
		retryable := httpStatus == 401 || httpStatus == 403 || httpStatus == 429
		return CreateResult{
			OK:           false,
			Message:      formatCreationRawResponseError(httpStatus, data, payload),
			Retryable:    retryable,
			Uncertain:    false,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: redactCreationValue(sanitizeRawResponseBody(data), payload, 0),
		}
	}
	var body map[string]any
	if err := common.Unmarshal(data, &body); err != nil || body == nil {
		return CreateResult{
			OK:           false,
			Message:      formatCreationRawResponseError(httpStatus, data, payload),
			Retryable:    false,
			Uncertain:    true,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: redactCreationValue(sanitizeRawResponseBody(data), payload, 0),
		}
	}
	sanitizedBody := sanitizeDownstreamValue(body, "", 0)
	successVal, hasSuccess := body["success"]
	if !hasSuccess {
		redacted := redactCreationValue(sanitizedBody, payload, 0)
		return CreateResult{
			OK:           false,
			Message:      formatCreationRawResponseError(httpStatus, data, payload),
			Retryable:    false,
			Uncertain:    true,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: redacted,
		}
	}
	successBool, isBool := successVal.(bool)
	if !isBool {
		redacted := redactCreationValue(sanitizedBody, payload, 0)
		return CreateResult{
			OK:           false,
			Message:      formatCreationRawResponseError(httpStatus, data, payload),
			Retryable:    false,
			Uncertain:    true,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: redacted,
		}
	}
	if successBool {
		rid := extractRemoteID(body["data"])
		if rid == nil {
			rid = extractRemoteID(body)
		}
		return CreateResult{
			OK:           true,
			RemoteID:     rid,
			Retryable:    false,
			Uncertain:    false,
			HTTPStatus:   httpStatus,
			LatencyMs:    latencyMs,
			ResponseBody: sanitizedBody,
		}
	}

	message, _ := body["message"].(string)
	if message == "" {
		message = "unspecified rejection"
	}
	channelObj, _ := payload["channel"].(map[string]any)
	if gatewayFallback && channelObj != nil && channelObj["mode"] == "security_gateway" && strings.Contains(message, "安全网关已关闭") {
		var setting map[string]any
		settingStr, _ := channelObj["setting"].(string)
		if common.UnmarshalJsonStr(settingStr, &setting) == nil && setting != nil {
			if proxyStr, ok := setting["security_gateway_custom_proxy_address"].(string); ok && proxyStr != "" {
				ordinary := make(map[string]any, len(channelObj))
				for k, v := range channelObj {
					ordinary[k] = v
				}
				cleanedSetting := make(map[string]any, len(setting)+2)
				for k, v := range setting {
					if !strings.HasPrefix(k, "security_gateway_") {
						cleanedSetting[k] = v
					}
				}
				cleanedSetting["proxy"] = proxyStr
				cleanedSetting["mode"] = "managed_socks5"
				if encoded, err := common.Marshal(cleanedSetting); err == nil {
					ordinary["setting"] = string(encoded)
					ordinary["mode"] = "managed_socks5"
					delete(ordinary, "security_gateway_timeline")
					fallbackPayload := make(map[string]any, len(payload))
					for k, v := range payload {
						fallbackPayload[k] = v
					}
					fallbackPayload["channel"] = ordinary
					return c.CreateChannel(ctx, fallbackPayload, false)
				}
			}
		}
	}

	sanitizedBody = redactCreationValue(sanitizedBody, payload, 0)
	redactedMessage := redactCreationSecrets(message, payload)
	lowerMsg := strings.ToLower(redactedMessage)
	retryable := strings.Contains(lowerMsg, "unauthorized") ||
		strings.Contains(lowerMsg, "invalid access token") ||
		strings.Contains(lowerMsg, "rate limit") ||
		strings.Contains(lowerMsg, "too many") ||
		strings.Contains(redactedMessage, "频繁") ||
		strings.Contains(redactedMessage, "限流")
	rawErr := formatCreationRawResponseError(httpStatus, data, payload)
	if encoded, encErr := common.Marshal(sanitizedBody); encErr == nil {
		rawErr = truncateString(string(encoded), 2000)
	}
	return CreateResult{
		OK:           false,
		Message:      rawErr,
		Retryable:    retryable,
		Uncertain:    false,
		HTTPStatus:   httpStatus,
		LatencyMs:    latencyMs,
		ResponseBody: sanitizedBody,
	}
}

func redactCreationValue(v any, payload map[string]any, depth int) any {
	if v == nil || payload == nil || depth > 12 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = redactCreationValue(item, payload, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = redactCreationValue(item, payload, depth+1)
		}
		return out
	case string:
		return redactCreationSecrets(val, payload)
	default:
		return v
	}
}

func redactCreationSecrets(message string, payload map[string]any) string {
	channelObj, _ := payload["channel"].(map[string]any)
	if channelObj != nil {
		for _, field := range []string{"key", "openai_organization", "base_url", "setting", "settings"} {
			if val, ok := channelObj[field].(string); ok && val != "" {
				message = strings.ReplaceAll(message, val, "[redacted]")
				if field == "key" {
					for line := range strings.SplitSeq(val, "\n") {
						line = strings.TrimSpace(line)
						if line == "" {
							continue
						}
						message = strings.ReplaceAll(message, line, "[redacted]")
						if strings.Contains(line, "|") {
							for part := range strings.SplitSeq(line, "|") {
								part = strings.TrimSpace(part)
								if len(part) >= 6 {
									message = strings.ReplaceAll(message, part, "[redacted]")
								}
							}
						}
						if strings.HasPrefix(line, "{") {
							var cred map[string]any
							if common.UnmarshalJsonStr(line, &cred) == nil && cred != nil {
								for _, secretField := range []string{"private_key", "private_key_id", "access_token", "refresh_token", "client_secret"} {
									if sv, ok := cred[secretField].(string); ok && len(strings.TrimSpace(sv)) >= 6 {
										message = strings.ReplaceAll(message, sv, "[redacted]")
									}
								}
							}
						}
					}
				}
			}
		}
		var proxyValues []string
		if settingStr, ok := channelObj["setting"].(string); ok && settingStr != "" {
			var setting map[string]any
			if common.UnmarshalJsonStr(settingStr, &setting) == nil && setting != nil {
				if p, ok := setting["proxy"].(string); ok && p != "" {
					proxyValues = append(proxyValues, p)
				}
				if p, ok := setting["security_gateway_custom_proxy_address"].(string); ok && p != "" {
					proxyValues = append(proxyValues, p)
				}
			}
		}
		if gw, ok := payload["security_gateway"].(map[string]any); ok && gw != nil {
			if p, ok := gw["proxy_address"].(string); ok && p != "" {
				proxyValues = append(proxyValues, p)
			}
		}
		for _, proxyRaw := range proxyValues {
			secrets := make(map[string]bool)
			secrets[proxyRaw] = true
			secrets[strings.ReplaceAll(proxyRaw, "/", `\/`)] = true
			if unescaped, err := url.QueryUnescape(proxyRaw); err == nil && unescaped != "" {
				secrets[unescaped] = true
			}
			if parsed, err := url.Parse(proxyRaw); err == nil {
				if parsed.Host != "" {
					secrets[parsed.Host] = true
				}
				if parsed.User != nil {
					if u := parsed.User.Username(); u != "" {
						secrets[u] = true
					}
					if p, ok := parsed.User.Password(); ok && p != "" {
						secrets[p] = true
					}
					secrets[parsed.User.String()+"@"+parsed.Host] = true
				}
			}
			ordered := make([]string, 0, len(secrets))
			for s := range secrets {
				if s != "" {
					ordered = append(ordered, s)
				}
			}
			slices.SortFunc(ordered, func(a, b string) int { return len(b) - len(a) })
			for _, s := range ordered {
				message = strings.ReplaceAll(message, s, "[redacted]")
			}
		}
	}
	message = strings.ReplaceAll(message, "\n", " ")
	message = strings.ReplaceAll(message, "\r", " ")
	return message
}

func extractRemoteID(data any) *int {
	switch v := data.(type) {
	case map[string]any:
		for _, key := range []string{"channel_id", "id"} {
			if id, ok := parseJSONInt(v[key]); ok && id > 0 {
				return &id
			}
		}
		if ids, ok := v["ids"].([]any); ok && len(ids) == 1 {
			if id, okID := parseJSONInt(ids[0]); okID && id > 0 {
				return &id
			}
		}
		return extractRemoteID(v["items"])
	case []any:
		if len(v) == 1 {
			return extractRemoteID(v[0])
		}
	}
	return nil
}

func (c *DownstreamClient) GetHourlyData(ctx context.Context, start int64, end int64) ([]DownstreamHourlyRow, error) {
	q := url.Values{}
	q.Set("start_timestamp", strconv.FormatInt(start, 10))
	q.Set("end_timestamp", strconv.FormatInt(end-1, 10))
	q.Set("default_time", "hour")
	resp, data, err := c.doRequest(ctx, http.MethodGet, c.baseURL+"/api/data/?"+q.Encode(), nil, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		msg, _ := formatHTTPError(resp.StatusCode, data)
		return nil, newDispatchError(msg)
	}
	var body struct {
		Success bool                  `json:"success"`
		Message string                `json:"message"`
		Data    []DownstreamHourlyRow `json:"data"`
	}
	if err := common.Unmarshal(data, &body); err != nil {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	if !body.Success {
		return nil, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	return body.Data, nil
}

func (c *DownstreamClient) GetLogStatQuota(ctx context.Context, start int64, end int64) (int64, error) {
	q := url.Values{}
	q.Set("type", "2")
	q.Set("start_timestamp", strconv.FormatInt(start, 10))
	q.Set("end_timestamp", strconv.FormatInt(end-1, 10))
	resp, data, err := c.doRequest(ctx, http.MethodGet, c.baseURL+"/api/log/stat?"+q.Encode(), nil, 30*time.Second)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode >= 400 {
		msg, _ := formatHTTPError(resp.StatusCode, data)
		return 0, newDispatchError(msg)
	}
	var body map[string]any
	if err := common.Unmarshal(data, &body); err != nil || body == nil {
		return 0, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	if body["success"] != true {
		return 0, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	dataObj, ok := body["data"].(map[string]any)
	if !ok {
		return 0, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	quotaVal, okQ := parseJSONInt64(dataObj["quota"])
	if !okQ {
		return 0, newDispatchError(formatRawResponseError(resp.StatusCode, data))
	}
	return quotaVal, nil
}

// ProbeAzure sends a minimal probe request to an Azure OpenAI deployment to capture
// region, offer type, TPM/RPM limits, and classify GlobalStandard Tier using table.
func ProbeAzure(ctx context.Context, baseURL string, key string, modelName string, apiVersion string, table model.AzureTierTable, timeout time.Duration) AzureProbeResult {
	var out AzureProbeResult
	lowerModel := strings.ToLower(modelName)
	useEmbeddings := strings.Contains(lowerModel, "embedding")
	targetURL := strings.TrimRight(baseURL, "/") + "/openai/v1/responses"
	if useEmbeddings {
		targetURL = fmt.Sprintf("%s/openai/deployments/%s/embeddings?api-version=%s", strings.TrimRight(baseURL, "/"), url.PathEscape(modelName), url.QueryEscape(apiVersion))
	}
	client, err := buildHTTPClient("", timeout, false)
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	defer client.CloseIdleConnections()

	var payload map[string]any
	if useEmbeddings {
		payload = map[string]any{
			"input": "hi",
		}
	} else {
		payload = map[string]any{
			"model":             modelName,
			"input":             []map[string]any{{"role": "user", "content": "hi"}},
			"max_output_tokens": 64,
		}
	}
	raw, err := common.Marshal(payload)
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	req.Header.Set("api-key", key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	st := resp.StatusCode
	out.Status = &st
	out.Region = strings.ToLower(strings.Join(strings.Fields(resp.Header.Get("x-ms-region")), ""))
	out.Offer = strings.TrimSpace(resp.Header.Get("azureai-fe-offer-type"))
	if tpm, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("x-ratelimit-limit-tokens")), 10, 64); err == nil {
		out.TPM = &tpm
	}
	if rpm, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("x-ratelimit-limit-requests")), 10, 64); err == nil {
		out.RPM = &rpm
	}
	if !strings.EqualFold(out.Offer, "ptum") && out.TPM != nil && *out.TPM > 0 {
		out.Tier = classifyAzureTier(table, modelName, *out.TPM)
	}
	if resp.StatusCode == http.StatusOK {
		var parsed map[string]any
		if common.Unmarshal(body, &parsed) == nil && parsed != nil {
			if version, ok := parsed["model"].(string); ok {
				out.Version = version
			}
		}
	}
	if resp.StatusCode >= 400 {
		out.Error = formatRawResponseError(resp.StatusCode, body)
	}
	return out
}

func classifyAzureTier(table model.AzureTierTable, modelName string, tpm int64) *int {
	if modelName == "" || tpm <= 0 {
		return nil
	}
	trimmed := strings.TrimSpace(modelName)
	for _, row := range table.Rows {
		if !strings.EqualFold(row.Model, trimmed) {
			continue
		}
		tier := 1
		var reached int64
		for i, limit := range row.TPM {
			if limit > reached && limit <= tpm {
				tier = i + 1
				reached = limit
			}
		}
		return &tier
	}
	return nil
}

// ProbeOpenAI sends a minimal probe request to an OpenAI-compatible channel to
// capture TPM/RPM rate-limit headers and classify Usage Tier (1–5) using table.
func ProbeOpenAI(ctx context.Context, baseURL string, key string, proxyURL string, modelName string, table model.OpenAITierTable, timeout time.Duration) OpenAIProbeResult {
	var out OpenAIProbeResult
	trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedBase == "" {
		trimmedBase = "https://api.openai.com"
	}
	trimmedBase, _ = strings.CutSuffix(trimmedBase, "/v1")

	lowerModel := strings.ToLower(strings.TrimSpace(modelName))
	var targetURL string
	var payload map[string]any
	switch {
	case strings.Contains(lowerModel, "embedding") || strings.Contains(lowerModel, "embed"):
		targetURL = trimmedBase + "/v1/embeddings"
		payload = map[string]any{
			"model": modelName,
			"input": "hi",
		}
	case strings.Contains(lowerModel, "codex") ||
		strings.Contains(lowerModel, "deep-research") ||
		strings.HasPrefix(lowerModel, "gpt-5-pro") ||
		strings.HasPrefix(lowerModel, "gpt-5.4-pro") ||
		strings.HasPrefix(lowerModel, "o1-pro") ||
		strings.HasPrefix(lowerModel, "o3-pro") ||
		strings.HasPrefix(lowerModel, "gpt-6.1-sol") ||
		strings.HasPrefix(lowerModel, "gpt-6-sol"):
		targetURL = trimmedBase + "/v1/responses"
		payload = map[string]any{
			"model":             modelName,
			"input":             []map[string]any{{"role": "user", "content": "hi"}},
			"max_output_tokens": 64,
		}
	default:
		targetURL = trimmedBase + "/v1/chat/completions"
		payload = map[string]any{
			"model":    modelName,
			"messages": []map[string]any{{"role": "user", "content": "hi"}},
		}
		if strings.HasPrefix(lowerModel, "o1") ||
			strings.HasPrefix(lowerModel, "o3") ||
			strings.HasPrefix(lowerModel, "o4") ||
			strings.HasPrefix(lowerModel, "gpt-5") ||
			strings.HasPrefix(lowerModel, "gpt-6") {
			payload["max_completion_tokens"] = 64
		} else {
			payload["max_tokens"] = 16
		}
	}

	client, err := buildHTTPClient(strings.TrimSpace(proxyURL), timeout, false)
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	defer client.CloseIdleConnections()

	raw, err := common.Marshal(payload)
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		out.Error = SafeFailure(err)
		return out
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	st := resp.StatusCode
	out.Status = &st
	if tpm, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("x-ratelimit-limit-tokens")), 10, 64); err == nil && tpm > 0 {
		out.TPM = &tpm
		out.Tier = model.ClassifyOpenAITier(table, modelName, tpm)
	}
	if rpm, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("x-ratelimit-limit-requests")), 10, 64); err == nil && rpm > 0 {
		out.RPM = &rpm
	}
	if resp.StatusCode == http.StatusOK {
		var parsed map[string]any
		if common.Unmarshal(body, &parsed) == nil && parsed != nil {
			if version, ok := parsed["model"].(string); ok {
				out.Version = version
			}
		}
	}
	if resp.StatusCode >= 400 {
		out.Error = formatRawResponseError(resp.StatusCode, body)
	}
	return out
}
