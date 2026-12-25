# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Read gate (mandatory)

At the start of every session and every new task, before planning, coding, reviewing, or answering a project question, Read the repo-root `AGENTS.md` in full with the Read tool. Claude Code does not reliably inline an `@AGENTS.md` import, and memory, summaries, a grep, or an earlier turn's mention are not a substitute. Follow every rule in it for the rest of the work.

- If the task touches `web/`, also Read `web/AGENTS.md` before editing frontend files.
- If the task touches billing as defined under **Billing rules (mandatory read gate)** in `AGENTS.md`, also Read `.agents/rules/billing.md` in full before planning or editing. Tasks outside that definition may skip it.

`AGENTS.md` covers the tech stack, coding rules (JSON wrappers, cross-database SQL, relay DTO pointer fields, module independence, test quality), i18n, protected project identity, and the PR/issue workflow (`.agents/github/`). This file does not repeat them.

## Commands

### Backend (Go)

The root `main` package embeds `web/dist` (`//go:embed`). If `web/dist` is missing, build the frontend or create a placeholder (`mkdir -p web/dist && touch web/dist/index.html`) before building, vetting, or testing the root module.

```bash
go run .                                          # server on :3000; SQLite one-api.db when SQL_DSN is unset
make test                                         # all four Go modules with GOWORK=off (what CI runs)
GOWORK=off go test ./service/ -run TestName -count=1   # single test
GOWORK=off go vet ./...
(cd relaykit && GOWORK=off go build ./...)        # same for tokenkit/ and pluginkit/; required when touching them
```

CI (`.github/workflows/ci.yml`) runs `go vet` and `go build` in each of the four modules independently, then `make test`; the frontend job pins Bun 1.4.4 and runs `bun check -b` and `bun run test`.

Go tests that need a database open an in-memory SQLite in `TestMain` and `AutoMigrate` the models they use (e.g. `model/task_cas_test.go`). This does not satisfy the three-database verification that `AGENTS.md` requires for database-affecting changes.

### Frontend (`web/`, Bun)

```bash
bun install
bun run dev -- --port 5173      # proxies API requests to :3000
bun check -b                    # typecheck (Bun 1.4+; on Bun 1.3.x use `bunx tsc -b`)
bun run lint                    # oxlint, includes the project/intl-locale rule
bun run test                    # vitest; single file: bun run test src/<path>/__tests__/<name>.test.ts
bun run format                  # oxfmt wrapper that preserves protected license headers
bun run i18n:sync
bun run build
bun run lint:plugins            # oxlint for plugins/tasks JS (format:plugins / format:plugins:check for oxfmt)
```

### Docker dev stack

```bash
make dev-api           # backend (Dockerfile.dev, placeholder web/dist) + Postgres 15 + Redis
make dev-api-rebuild   # rebuild the backend container after Go changes
make dev-web           # Rsbuild dev server on :5173
make reset-setup       # reset the setup wizard state (docker Postgres or local SQLite)
```

Key environment variables (see `.env.example`): `SQL_DSN` (unset = SQLite), `LOG_SQL_DSN` (separate log DB, may be ClickHouse), `REDIS_CONN_STRING`, `SESSION_SECRET`, `NODE_TYPE=slave` (non-master node), `BATCH_UPDATE_ENABLED`.

## Architecture

### Relay request path (`/v1/...`)

1. `router/relay-router.go`: `TokenAuth` (API token → user, group) → `ModelRequestRateLimit` → `Distribute` (`middleware/distributor.go`: reads the model from the body and selects a channel by group, model and priority).
2. `controller.Relay(c, types.RelayFormatX)` (`controller/relay.go`): builds `RelayInfo`, runs the channel retry loop (`service.DecideRelayRetry`), and settles quota with `service.SettleBilling`. Pre-consumption lives in `service/billing.go` / `service/quota.go`.
3. The per-format handler in `relay/*_handler.go` calls `relay.GetAdaptor(apiType)` (`relay/relay_adaptor.go`), which returns the provider's `channel.Adaptor` from `relay/channel/<provider>/`. The adaptor converts the request, sends it, and returns usage from `DoResponse`.

Channel type maps to API type in `common/api_type.go` (`ChannelType2APIType`); API types are in `constant/api_type.go`, channel types in `constant/channel.go`. A new provider needs all three plus a `GetAdaptor` case. Protocol DTOs and cross-format conversion (OpenAI ↔ Claude ↔ Gemini ↔ Responses) live in the independent `relaykit/` module; host-side types live in `dto/` and `types/`.

### Async tasks and plugins

Video, image, music and Midjourney jobs use `channel.TaskAdaptor` (`relay/channel/adapter.go`), whose billing hooks are `EstimateBilling`, `AdjustBillingOnSubmit` and `AdjustBillingOnComplete`. Submission goes through `controller.RelayTask`; polling runs as a scheduled system task. JavaScript task plugins in `plugins/tasks/` (embedded via `plugins/embed.go`) implement the same flow through `pkg/jsplugin/` and `pluginkit/`. Plugin tests live in `plugins/*_test.go`.

### Configuration

Runtime settings live in the DB `options` table and are loaded into memory by `model/option.go` (`InitOptionMap`, periodic `SyncOptions`). Structured settings under `setting/**` register with `config.GlobalConfig` (`setting/config/`) and persist as flattened `<config>.<field>` option keys. Environment variables are read at startup (`common/init.go`, `common.InitEnv`).

### Multi-node and background work

A node is master unless `NODE_TYPE=slave`. Periodic jobs (channel tests, balance updates, upstream model updates, task polling) are registered in `controller.RegisterScheduledSystemTasks` and executed by `service.StartSystemTaskRunner`, which deduplicates across masters with a DB lease. The channel cache, options and Casbin policies (`authz.StartPolicySync`) re-sync on `SyncFrequency`, so changes propagate between instances. `main.go` shows the full startup order.

### Authorization and audit

Casbin authorization lives in `service/authz/` (one `resources_*.go` per resource). Route guards are `UserAuth` / `AdminAuth` / `RootAuth` / `TokenAuth` in `middleware/auth.go`; access-token scopes are in `middleware/access_token_routes.go`. Sensitive admin actions write audit logs (`middleware/audit.go`, `controller/audit.go`). `model/audit_severity.go` classifies each event once, and the same rules set the stored `severity` and decide real-time security alerts (`service/security_alert.go`).

## This branch: channel supply hub (fork-specific)

This repository is a production fork (`origin` is `langjk/new-api`) of upstream QuantumNous/new-api. The `release/*-prod` branch turns the gateway into a **channel supply hub**:

1. Suppliers (non-root admins) upload upstream accounts, mostly Azure, as channels.
2. The hub preflights each channel and records its Azure tiers and regions.
3. The dispatcher pushes channels by group to several downstream new-api sales sites.
4. Downstream usage is synced back and accounted per channel and per owner.
5. Dead channels are finalized and settled.

None of this exists upstream (`git log origin/main..HEAD` shows the fork's history). Upstream is merged in periodically, and the fork's channel security controls must survive each merge.

- **Dispatcher**: `service/dispatcher/`. `runner.go` holds every job; it runs only on the master node (`dispatcher.StartGlobal()` in `main.go`).
  - Config: the `DispatchConfig` option (`model/dispatch_config.go`). Delivery state: `model/dispatch_state.go`.
  - Root-only API `/api/dispatcher/*` (`controller/dispatcher.go`). UI in `web/src/features/system-settings/operations/dispatcher-*`.
  - Routing: a channel's groups map to downstream groups, in `prefix` or `exact` routing mode. The channel is created through the downstream's `/api/channel/` API and named `mang-<creator remark>-…`.
  - Per-channel delivery status is stored as JSON text in `channels.dispatch_info`. Repush and bind-existing requests: `model/dispatch_request.go`, `controller/channel_dispatch.go`.
  - Usage sync per downstream `statistics_mode` (`data` | `log_stat` | `none`).
  - Dead-channel finalization: after 7 days without usage change, or when the remote channel returns 404 or is deleted. Supplier downstreams such as `man` also get a 24h fallback settlement. Channels in `UsageDeadGroup` are never routed.
  - Also: group-ratio sync, dashboard sync, Azure tier probing, and persisted sync logs (Root sees everything; other admins get a trimmed view of their own channels' sync logs at `/api/channel/sync-logs`).
- **Azure**:
  - Per-model tier, region and PTU are stored in `channels.azure_meta`.
  - Tier table: `model/azure_tiers.go`, `controller/azure_tiers.go`. Region and tier filters: `controller/channel_azure_filter.go`.
  - Tier guard: when `AzureGuardEnabled`, an Azure channel below `AzureGuardMinTier` is not routed to a downstream group whose name contains `AzureGuardKeyword`, and existing deliveries there are archived.
- **Channel ownership and supplier limits**: `channels.creator_id` records the uploader. `controller/channel_authz.go` enforces:
  - ownership (`ChannelOwnerGuard`);
  - read-only and server-only fields;
  - allowed channel types and base URLs for non-root creators;
  - SSRF checks on base URLs and proxies;
  - redaction of `dispatch_info` for non-root callers.

  A channel's base URL cannot change after creation, and the multi-key creation mode was removed. A non-root creator cannot change a channel's key either, even with `channel.sensitive_write` (which creating channels also needs); a new key means a new channel. Root can still change keys.
- **Proxy pool and preflight**: Root-managed proxy pool in `controller/proxy_pool.go`. `controller/channel_preflight.go` tests channels through the pool before dispatch and disables invalid ones under the automatic-disable policy.
- **Usage dashboards**: downstream usage and per-owner consumption totals, in `controller/downstream_usage.go` and `controller/channel_usage_totals.go`.
- **Security hardening**:
  - Most management routes are Root-only: users, redemptions, subscriptions, global logs and data (`GET /api/log/` and `GET /api/data/` give other admins only their own account's; `GET /api/log/stat` and `GET /api/user/` also cover their sub-accounts), tasks, models, vendors, deployments, ops, audit, the authz catalog, API keys, the playground, and channel deletion.
  - Strong-password policy and a mandatory password change at first login (`model/user.go`, `controller/user.go`).
  - Real-time alerts on sensitive operations, with a Feishu/Lark bot webhook (`service/security_alert.go`).
  - Supplier auditing: every supplier request is audited, reads included (`beginAdminAudit` in `middleware/audit.go`; repeated list/search reads are merged within 5 minutes). Ownership denials are recorded as `authz.denied`. Channel updates record changed fields with non-secret before and after values. Only root may change channel groups. A supplier changing a model mapping, re-enabling an automatically disabled channel, or (as a top-level supplier) changing the model list of a sub-account's channel is medium severity: routine supplier work that the audit log records and shows but that raises no real-time alert. Only high and critical events are pushed (`service/security_alert.go`). The high-severity `supplier_channel_key_change` rule stays as a backstop in case the key lock is lost in an upstream merge.
  - Early intrusion signs (`service/security_intrusion.go`; thresholds are constants): password guessing spread over many IPs (per account and site-wide), anonymous API scans (`middleware.AnonymousProbeMonitor`, stored only as one summary event, `security.anonymous_probe`), a root access token used from a new /24 network, a revoked or expired token still in use, and a supplier sign-in from a new country on a new device once the account is 3 days old. Repeated denials of the same read are reported once a day, new routes at once. A change of the alert settings always alerts, to the previous destination too. Failed webhook deliveries are retried for about 20 minutes, and the `security_alert_heartbeat` system task confirms daily that the channel works.
  - Automatic response to repeated high-risk operations (`service/security_auto_response.go`, run from the audit hook): 5 high or critical audit events within 10 minutes disable a non-root account (its own password change, access token changes and token key reads do not count); 10 within 10 minutes put root into a 30-minute cooldown in which `authHelper` refuses its write requests. The cooldown is stored as a `security.root_cooldown` audit event so every node enforces it. The thresholds are constants, not settings, so a compromised root cannot relax them.
