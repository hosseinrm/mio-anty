# Command implementation and verification results

Scope: `internal/commands/*.go`, command tests, and this report. Canonical project task status remains `.engineering/state.json`. Source baseline: `sources/command_detail.md`, `sources/detail.md`, SRS, checker/database contracts, and the embedded 261-entry catalog. Root professional-backend-logging and professional-go-dockerization instructions were read; this task adds safe denial logging/audit and uses the existing private Linux AMD64 test container, without changing container/build ownership.

## Implemented behavior

- Shared source command parser, bounded duration/input validation, complete 261-entry catalog parse test, group/private registration, verified original Telegram creator and bot identity/capability checks.
- Owner-only roles/UPanel; fine-grained lock/filter/warning/ban/mute/engagement/statistics authorities; VIP utility access granted explicitly by SRS5.4; no generic VIP management authority. Warning policy writes require MANAGE_WARNINGS. Expired UPanel grants/restrictions display effectively and a deliberate toggle clears the prior expiry.
- Redis sessions bind bot/group/user/context; short versioned callback payloads stay within 64 bytes. UPanel reserves the rendered version before PostgreSQL mutation, authorizes inside ChangePolicy, and stores a reservation bound to exact durable update/callback so crash retries can resume without double toggles. Completed retries re-render; stale buttons from new updates cannot mutate.
- Auto-Answer uses canonical ALL_USERS/PROMOTED_ONLY/OWNERS_ONLY audiences, correct step checks, normalized trigger reuse, bounded responses/media captions, durable mutation receipts and session continuation. Foreign contexts and wrong-step audience callbacks cannot advance state. Workflow content that happens to be a command name remains workflow content.
- Canonical welcome/rules/filter settings; group-scope nickname relational CRUD and list clearing; raw observed statistics; warning/restriction records and truthful queued moderation; known-list cleanup using Telegram group-default permissions; immutable creator protection. Exempt lists recognize persisted REGULAR+feature-exemption projections.
- Unicode font variants, full current-month UTC calendar, ID/basic info, source Echo text+reply+command deletion, profile photo lookup using getUserProfilePhotos, encrypted invite CRUD, confirmed CreateLink metadata, Pin/UNPIN_MESSAGE, SetPhoto image action, static ToPhoto action.
- Sticker personal-pack lifecycle: stable automatically generated names, getMe bot-ID verification, default/latest pack selection through store, CREATE/ADD/owned DELETE_STICKER/DELETE_PACK, PackList status, pending/unknown guards. Photo AddSticker uses the shared conversion/Telegram transport implementation. Mutating create/add outcomes never assume success; unknown outcomes remain quarantined.
- Callback acknowledgments; unregistered/setup action scope zero; UTF-16-bounded reply chunks; safe denial event/metric and authoritative denial audit. No raw message/command text in logs.

## Executed checks

Working directory: `/run/media/ramsein/god/projects/group-managment-v2-Dec9`.

- `gofmt -w internal/commands` — PASS.
- `go test -race ./internal/commands` — PASS on host; integration tests skip there without service variables. Pure unit behavior includes catalog parsing, permissions, filter normalization, category guide+Back, callback size/versioning, fonts/calendar, invite validation, setup scope, stable pack names, denial redaction/metrics and UTF-16 reply limits.
- `go vet ./internal/commands` — PASS before final upstream converter dependency/expiry edits; final rerun tracked below.
- Private Docker runner below — PASS16 tests, including six real PostgreSQL+Redis workflows under `-race`, final successful run 2.101s before final UPanel effective-expiry display adjustment. Full output: `.engineering/evidence/commands-integration.txt`. Final rerun after upstream changes recorded below.

```bash
docker run --rm --network tgm-v1-dev_tgm-backend \
  -v "$PWD:/workspace:ro" \
  -v /run/media/ramsein/god/security-tools/go-cache/pkg/mod:/go/pkg/mod:ro \
  -v "$PWD/.secrets:/run/secrets:ro" \
  -v "$PWD/.engineering/local/go-build:/root/.cache/go-build" \
  -w /workspace -e GOTOOLCHAIN=local -e GOPROXY=off \
  -e TEST_DATABASE_URL_FILE=/run/secrets/database_url \
  -e TEST_MIGRATION_DATABASE_URL_FILE=/run/secrets/migration_database_url \
  -e TEST_REDIS_ADDR=redis:6379 -e TEST_REDIS_USER=tgm \
  -e TEST_REDIS_PASSWORD_FILE=/run/secrets/redis_password \
  golang:1.26.11-bookworm go test -race -count=1 -v ./internal/commands
```

Real-service checks exercised PostgreSQL policy/engagement/filter/nickname writes, warning/ban duplicate receipts and cleanup, encrypted link CRUD, photo/profile/timed-pin/static-conversion intents, concurrent UPanel single mutation, forged Moderator owner-only denial, Redis answer audience/content isolation, durable pack lifecycle/ownership/UNKNOWN outcomes, self-ASL erasure, and UPanel crash reservation recovery before/after durable commit. No direct SQL is issued by command implementation or command tests; repository APIs own persistence.

Observed failures repaired by owning agents: pack CREATE first failed the original ACTIVE/DISABLED check constraint; additive migration0018 removed the obsolete constraint and the full pack test passed. Temporary compile failures occurred during simultaneous store/model expiry and transport/dependency edits; these are not represented as successful checks.

## Limits and evidence boundaries

No real Telegram bot token, creator-controlled group, or HTTPS webhook was supplied. The command tests use real PostgreSQL+Redis and a synthetic Telegram HTTP read server; action completion is explicitly simulated through the real durable action repository. Transport conversion/multipart behavior and whole-runtime delivery are validated separately by main/release owners. Local tests do not establish live Telegram or production acceptance.

Only English help is supplied. Recurring AutoLock/Clean/Stats syntax, ForceAdd attribution, ForceJoin destinations, AddAdmin semantics, ownership transfer, ranking formula, and unavailable classifiers remain explicit source decisions. External providers and animated/video media rendering are not fabricated. Calendar events and unavailable historical/member-inventory data are labeled unavailable. ASL creation/read is privacy-gated while self-erasure works. Operator-reviewed known-list cleanup is bounded to 100 restrictions per request.

## Complete source-syntax dispositions

Each catalog entry below is classified independently. IMPLEMENTED means a real local handler exists, with external mutation outcomes queued/confirmed separately. It does not mean live Telegram acceptance. CONFIG_ONLY and IMPLEMENTED_PARTIAL describe their exact limits above; other statuses return explicit user-facing reasons and do not claim feature execution.


| Disposition | Source entries |
|---|---|
| CAPABILITY_LIMIT | 5 |
| CONFIG_ONLY | 14 |
| CONVERSION_UNAVAILABLE | 2 |
| IMPLEMENTED | 186 |
| IMPLEMENTED_KEY_REQUIRED | 4 |
| IMPLEMENTED_KNOWN | 5 |
| IMPLEMENTED_OBSERVED | 6 |
| IMPLEMENTED_PARTIAL | 1 |
| IMPLEMENTED_STATIC | 1 |
| PRIVACY_GATED | 4 |
| PROVIDER_UNCONFIGURED | 11 |
| SOURCE_DECISION | 22 |

| Catalog ID | Source syntax | Disposition | Reason |
|---|---|---|---|
| CMD-001 | `/start` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-SETUP-GPID | `gpid` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-002 | `Lock Link` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-003 | `Unlock Link` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-004 | `Lock Hyper` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-005 | `Unlock Hyper` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-006 | `Lock Username` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-007 | `Unlock Username` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-008 | `Lock Hashtag` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-009 | `Unlock Hashtag` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-010 | `Lock English` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-011 | `Unlock English` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-012 | `Lock Persian` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-013 | `Unlock Persian` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-014 | `Lock Text` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-015 | `Unlock Text` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-016 | `Lock badword` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-017 | `Unlock badword` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-018 | `Lock Game` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-019 | `Unlock Game` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-020 | `Lock TgService` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-021 | `Unlock TgService` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-022 | `Lock Inline` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-023 | `Unlock Inline` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-024 | `Lock Bot` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-025 | `Unlock Bot` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-026 | `Lock BotAdder` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-027 | `Unlock BotAdder` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-028 | `Lock Forward` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-029 | `Unlock Forward` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-030 | `Lock Emoji` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-031 | `Lock OneEmoji` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-032 | `Lock JustEmoji` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-033 | `Unlock Emoji` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-034 | `Lock Edit` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-035 | `Unlock Edit` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-036 | `Lock EditMedia` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-037 | `Unlock EditMedia` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-038 | `Lock Photo` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-039 | `Unlock Photo` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-040 | `Lock Sticker` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-041 | `Lock AnimatedSticker` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-042 | `Unlock Sticker` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-043 | `Unlock AnimatedSticker` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-044 | `Lock Gif` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-045 | `Unlock Gif` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-046 | `Lock Location` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-047 | `Unlock Location` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-048 | `Lock Contact` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-049 | `Unlock Contact` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-050 | `Lock Document` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-051 | `Unlock Document` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-052 | `Lock Pin` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-053 | `Unlock Pin` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-054 | `Lock Command` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-055 | `Unlock Command` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-056 | `Lock Spoiler` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-057 | `Unlock Spoiler` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-058 | `Lock Video` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-059 | `Lock VideoNote` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-060 | `Unlock Video` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-061 | `Unlock VideoNote` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-062 | `Lock Audio` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-063 | `Lock Voice` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-064 | `Unlock Audio` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-065 | `Unlock Voice` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-066 | `Lock Cmd` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-067 | `Unlock Cmd` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-068 | `Lock Tabchi` | SOURCE_DECISION | Reliable detector rules/thresholds absent; command rejects enabling. |
| CMD-069 | `Lock Advertiser` | SOURCE_DECISION | Reliable detector rules/thresholds absent; command rejects enabling. |
| CMD-070 | `Lock Bio` | SOURCE_DECISION | Reliable detector rules/thresholds absent; command rejects enabling. |
| CMD-071 | `Unlock Tabchi` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-072 | `Unlock Advertiser` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-073 | `Unlock Bio` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-074 | `Settings` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-075 | `Limit On` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-076 | `Limit Off` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-077 | `LimitCount 5` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-078 | `LimitTime 60` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-079 | `Lock Media` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-080 | `UnLock Media` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-081 | `Lock Media 2 d` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-082 | `UnLock Media` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-083 | `Lock TMedia 15` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-084 | `UnLock TMedia` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-085 | `Strict On` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-086 | `Strict Off` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-087 | `StrictMode Mute` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-088 | `StrictMode Ban` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-089 | `StrictMode Warn` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-090 | `StrictMute 30` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-091 | `Lock Strict` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-092 | `UnLock Strict` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-093 | `AddAdmin` | SOURCE_DECISION | AddAdmin internal/Telegram privilege semantics unresolved (OQ-01). |
| CMD-094 | `RemAdmin` | SOURCE_DECISION | AddAdmin internal/Telegram privilege semantics unresolved (OQ-01). |
| CMD-095 | `AdminList` | SOURCE_DECISION | AddAdmin internal/Telegram privilege semantics unresolved (OQ-01). |
| CMD-096 | `SetMaxChar 150` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-097 | `SetMinChar 10` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-098 | `UnLock Char` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-099 | `SetAutoLock` | SOURCE_DECISION | Five schedule modes and command timing syntax missing (OQ-04). |
| CMD-100 | `RemAutoLock` | SOURCE_DECISION | Five schedule modes and command timing syntax missing (OQ-04). |
| CMD-101 | `AutoLockStatus` | SOURCE_DECISION | Five schedule modes and command timing syntax missing (OQ-04). |
| CMD-102 | `Lock Group` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-103 | `Lock Group 7 h` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-104 | `UnLock Group` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-105 | `Flood On` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-106 | `Flood Off` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-107 | `FloodMode Mute` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-108 | `FloodMode Ban` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-109 | `FloodMode Warn` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-110 | `FloodMode TMute` | SOURCE_DECISION | Temporary duration not supplied; never converted silently to permanent mute. |
| CMD-111 | `FloodCount 10` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-112 | `Warn` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-113 | `RemWarn` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-114 | `RemWarns` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-115 | `SetWarn 5` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-116 | `SetWarnBan` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-117 | `SetWarnMute` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-118 | `WarnList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-119 | `Clean WarnList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-120 | `Ban` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-121 | `UnBan` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-122 | `BanList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-123 | `Clean BanList` | IMPLEMENTED_KNOWN | Known authoritative records released using verified defaults; bounded 100-record batch. |
| CMD-124 | `Silent` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-125 | `UnSilent` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-126 | `SilentList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-127 | `Clean SilentList` | IMPLEMENTED_KNOWN | Known authoritative records released using verified defaults; bounded 100-record batch. |
| CMD-128 | `Kick` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-129 | `UnKick` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-130 | `Mute` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-131 | `UnMute` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-132 | `Ban+` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-133 | `UPanel` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-134 | `SetOwner` | SOURCE_DECISION | Verified original creator protected; ownership transfer unresolved (OQ-19). |
| CMD-135 | `RemOwner` | SOURCE_DECISION | Verified original creator protected; ownership transfer unresolved (OQ-19). |
| CMD-136 | `OwnerList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-137 | `Clean OwnerList` | SOURCE_DECISION | Verified original creator protected; ownership transfer unresolved (OQ-19). |
| CMD-138 | `Promote` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-139 | `Demote` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-140 | `ModList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-141 | `Clean ModList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-142 | `SetTempMod` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-143 | `SetVIP` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-144 | `RemVIP` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-145 | `VIPList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-146 | `Clean VIPList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-147 | `SetTempVIP` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-148 | `Exempt` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-149 | `RemExempt` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-150 | `ExemptList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-151 | `Clean ExemptList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-152 | `Del` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-153 | `SetAutoClean` | SOURCE_DECISION | Recurring cleanup timing syntax missing (OQ-08). |
| CMD-154 | `RemAutoClean` | SOURCE_DECISION | Recurring cleanup timing syntax missing (OQ-08). |
| CMD-155 | `AutoClean Stats` | SOURCE_DECISION | Recurring cleanup timing syntax missing (OQ-08). |
| CMD-156 | `Clean WarnList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-157 | `Clean BanList` | IMPLEMENTED_KNOWN | Known authoritative records released using verified defaults; bounded 100-record batch. |
| CMD-158 | `Clean SilentList` | IMPLEMENTED_KNOWN | Known authoritative records released using verified defaults; bounded 100-record batch. |
| CMD-159 | `Clean FilterList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-160 | `Clean ModList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-161 | `Clean ExemptList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-162 | `Clean VipList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-163 | `Clean Nicknames` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-164 | `Clean RestrictList` | IMPLEMENTED_KNOWN | Known authoritative records released using verified defaults; bounded 100-record batch. |
| CMD-165 | `Clean BlockList` | SOURCE_DECISION | Historical removal-record deletion versus active-ban revocation not distinguished. |
| CMD-166 | `Clean Fake` | CAPABILITY_LIMIT | No reliable complete member/deleted/fake inventory (OQ-16). |
| CMD-167 | `Clean Bots` | CAPABILITY_LIMIT | No reliable complete member/deleted/fake inventory (OQ-16). |
| CMD-168 | `Clean DeleteList` | CAPABILITY_LIMIT | No reliable complete member/deleted/fake inventory (OQ-16). |
| CMD-169 | `AddFilter` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-170 | `FilterWarn` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-171 | `FilterBan` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-172 | `FilterMute` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-173 | `RemFilter` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-174 | `FilterList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-175 | `Clean FilterList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-176 | `Filter` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-177 | `Panel PV` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-178 | `Welcome on` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-179 | `Welcome off` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-180 | `SetWelcome` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-181 | `GetWelcome` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-182 | `ReSetWelcome` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-183 | `SetWelcomeTime 30` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-184 | `SetWelcomeMedia` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-185 | `ForceAdd on` | CONFIG_ONLY | Off persists; enabling rejected pending reliable attribution (OQ-06). |
| CMD-186 | `ForceAdd off` | CONFIG_ONLY | Off persists; enabling rejected pending reliable attribution (OQ-06). |
| CMD-187 | `SetForceAdd 3` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-188 | `ForceAddTime 30` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-189 | `ForceAddTime off` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-190 | `SetForceAddText` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-191 | `DelForceAddText` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-192 | `ForceAddStatus All` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-193 | `ForceAddStatus New` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-194 | `CleanForceAdd` | SOURCE_DECISION | ForceAdd attribution/progress-reset semantics missing (OQ-06). |
| CMD-195 | `Stats` | IMPLEMENTED_OBSERVED | Raw accepted-update counts only; no historical reconstruction or undocumented ranking. |
| CMD-196 | `AddStats` | IMPLEMENTED_OBSERVED | Raw accepted-update counts only; no historical reconstruction or undocumented ranking. |
| CMD-197 | `RankStats` | SOURCE_DECISION | Ranking formula missing (OQ-10); raw counts available. |
| CMD-198 | `Stats 30` | IMPLEMENTED_OBSERVED | Raw accepted-update counts only; no historical reconstruction or undocumented ranking. |
| CMD-199 | `TotalStats` | IMPLEMENTED_OBSERVED | Raw accepted-update counts only; no historical reconstruction or undocumented ranking. |
| CMD-200 | `WeeklyStats` | IMPLEMENTED_OBSERVED | Raw accepted-update counts only; no historical reconstruction or undocumented ranking. |
| CMD-201 | `UserStats` | IMPLEMENTED_OBSERVED | Raw accepted-update counts only; no historical reconstruction or undocumented ranking. |
| CMD-202 | `SetAutoStats` | SOURCE_DECISION | Recurring statistics timing syntax missing (OQ-09). |
| CMD-203 | `RemAutoStats` | SOURCE_DECISION | Recurring statistics timing syntax missing (OQ-09). |
| CMD-204 | `StatsStatus` | SOURCE_DECISION | Recurring statistics timing syntax missing (OQ-09). |
| CMD-205 | `ForceJoin on` | CONFIG_ONLY | Off persists; enabling rejected pending destination setup workflow (OQ-05). |
| CMD-206 | `ForceJoin off` | CONFIG_ONLY | Off persists; enabling rejected pending destination setup workflow (OQ-05). |
| CMD-207 | `SetForceJoinText` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-208 | `DelForceJoinText` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-209 | `ForceJoinStatus` | CONFIG_ONLY | Canonical durable settings/status; enforcement remains disabled explicitly. |
| CMD-210 | `SetAnswer` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-211 | `AnswerList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-212 | `Clean AnswerList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-213 | `font` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-214 | `news` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-215 | `echo` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-216 | `time` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-217 | `date` | IMPLEMENTED_PARTIAL | Complete current UTC month calendar; event feed unconfigured. |
| CMD-218 | `bio` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-219 | `bio` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-220 | `fortune telling` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-221 | `AddSticker` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-222 | `DelSticker` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-223 | `CreatePack` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-224 | `DelPack` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-225 | `PackList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-226 | `ToPhoto` | IMPLEMENTED_STATIC | Static WebP/PNG conversion intent; animated/video frame rendering unavailable. |
| CMD-227 | `ToSticker` | CONVERSION_UNAVAILABLE | No validated animated/video/Lottie conversion and segmentation pipeline. |
| CMD-228 | `ToGIF` | CONVERSION_UNAVAILABLE | No validated animated/video/Lottie conversion and segmentation pipeline. |
| CMD-229 | `poem` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-230 | `joke` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-231 | `azan` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-232 | `currency` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-233 | `id` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-234 | `tr` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-235 | `info` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-236 | `JoinDate` | CAPABILITY_LIMIT | Telegram does not expose historical join time for unobserved memberships. |
| CMD-237 | `Nickname` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-238 | `SetNickname {Nickname}` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-239 | `DelNickname` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-240 | `NicknameList` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-241 | `Clean Nicknames` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-242 | `Tag` | CAPABILITY_LIMIT | Telegram does not enumerate full group membership (OQ-16). |
| CMD-243 | `Asl` | PRIVACY_GATED | ASL collection/read disabled pending subject consent and privacy contract; DelASL always available to subject. |
| CMD-244 | `MyAsl` | PRIVACY_GATED | ASL collection/read disabled pending subject consent and privacy contract; DelASL always available to subject. |
| CMD-245 | `SetAsl` | PRIVACY_GATED | ASL collection/read disabled pending subject consent and privacy contract; DelASL always available to subject. |
| CMD-246 | `DelAsl` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-247 | `SetGlobalAsl` | PRIVACY_GATED | ASL collection/read disabled pending subject consent and privacy contract; DelASL always available to subject. |
| CMD-248 | `Rules` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-249 | `SetRules` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-250 | `DelRules` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-251 | `getmeans` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-252 | `getpro` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-253 | `Link` | IMPLEMENTED_KEY_REQUIRED | Encrypted store; operator key required. CreateLink returns invitation only after confirmed API outcome. |
| CMD-254 | `SetLink` | IMPLEMENTED_KEY_REQUIRED | Encrypted store; operator key required. CreateLink returns invitation only after confirmed API outcome. |
| CMD-255 | `DelLink` | IMPLEMENTED_KEY_REQUIRED | Encrypted store; operator key required. CreateLink returns invitation only after confirmed API outcome. |
| CMD-256 | `CreateLink` | IMPLEMENTED_KEY_REQUIRED | Encrypted store; operator key required. CreateLink returns invitation only after confirmed API outcome. |
| CMD-257 | `Pin` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-258 | `Unpin` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
| CMD-259 | `Weather` | PROVIDER_UNCONFIGURED | No configured/tested provider or licensed corpus supplied (OQ-14). |
| CMD-260 | `SetPhoto` | IMPLEMENTED | Documented local handler; Telegram mutations persist as jobs, not assumed successful. |
