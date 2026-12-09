# Checker implementation contract

Read complete Content-Checker-Engine.md v1.1, current SRS v1.1, production_ready.md, original command_detail.md and detail.md from read-only sibling sources on 2026-12-09. Canonical task state remains state.json.

## Shared types and ownership

- Module `groupmanager`; `internal/model/model.go` contains Scope, User, Member, Lock, Filter, CounterPolicy, Policy, Entity, Message, Violation, Decision.
- Policy contains complete scope/revision/schema/hash, verified OwnerID, member roles/permission/exemption/restriction overlays, locks, strict types/action/duration, filters, flood/limit, character bounds, settings.
- Model.Policy is a mutable control-plane value only. checker.Compile deep-copies and validates it into private Snapshot fields. Snapshot.Policy returns a deep copy. No evaluation exposes mutable maps.
- checker.Registry holds atomic per-scope pointers. Activate refuses equal/older revisions. Pin loads once; Evaluate pins exactly once.
- Counter interface receives bot/group/user, kind, revision, window, update ID. Redis adapter alone performs atomic retry-deduplicated counters. No other checker I/O.
- Engine decisions distinguish COMPLETE, POLICY_UNAVAILABLE, DEPENDENCY_UNAVAILABLE, INVALID_MESSAGE. Missing policy and dependency failures never become ALLOW.

## Full lock registry derived from original sources

Link, Hyper, Username, Hashtag, English, Persian, Text, Badword, Game, TgService, Inline, Bot, BotAdder, Forward, Emoji, OneEmoji, JustEmoji, Edit, EditMedia, Photo, Sticker, AnimatedSticker, Gif, Location, Contact, Document, Pin, Command, Spoiler, Video, VideoNote, Audio, Voice, Cmd, Tabchi, Advertiser, Bio, Media, TMedia, Char, Group; separate Filter/Flood/Limit guard entries.

Unsupported essentials: Badword needs an approved vocabulary; Tabchi/Advertiser/Bio lack detection rules and bio inspection would require unsupported hot-path lookup; TMedia and Pin are scheduler/action workflows rather than synchronous delete locks. These names remain represented and cannot silently enable an unsupported detector.

Distinctions: Command forbids Telegram slash commands. Cmd gates ordinary users' entertainment access (default enabled), not message deletion. VideoNote aliases documented Selfie Video strict type only. AnimatedSticker includes Telegram animated/video stickers; ordinary Sticker remains distinct. Photo/video/audio/voice/document/animation etc remain individual characteristics.

## Permissions

- Owner derives only from verified original creator. No ordinary role assignment grants OWNER.
- Moderator management requires explicit named permission; Moderator cannot promote/demote or grant permissions. No blanket Moderator content bypass.
- VIP bypasses ordinary locks unless per-user Restrictions[checker] or Restrictions["*"] is true. VIP has no administrative power.
- Exempt bypasses exactly ForceAdd/ForceJoin/Limit, remains subject to locks/Flood.
- Expired roles become Regular at evaluation time, independent of scheduler delay.
- Scope mismatch denies access. Unknown roles, checkers, actions and permission names reject policy compilation.

## Explicit conservative defaults

- Unicode NFC and case-folded substring matching follows original word-filter wording “messages containing those words”. Optional exact whole-word mode is explicit; punctuation separates Unicode letter/number boundaries. No compatibility folding or Persian/Arabic-letter equivalence silently added.
- Multiple violations choose strongest configured action BAN > MUTE > RESTRICT > WARN > DELETE. This is an implementation rule, not a claim about DigiAnti; deleting flagged content remains separate so filter punishments delete and punish. Stable sort by checker/reason/filter ID makes order deterministic.
- Owner has management authority, but content-check bypass is not inferred. Explicit owner exemptions/permissions can be added only through supported product model.
- Flood example: more than Count in rolling 3 seconds; Limit: more than Count within configured fixed window, subsequent messages deleted until window expires. Actual Redis implementation owns exact window consistency and TTL.
- Emoji uses Unicode emoji scalar ranges plus grapheme segmentation and dice/custom emoji entities. Full Unicode emoji data compatibility is versioned with implementation dependency; false positives are covered in tests.
- Filter session termination is unspecified. UI cancellation button plus TTL may be provided as engineering workflow default, not an invented original text command.

## Reconciliation findings

- Current CCE v1.1 supersedes older in-memory Flood/Limit instructions. Redis counter failures propagate.
- Redis sessions supersede PostgreSQL workflow sessions.
- action_jobs/action_attempts are canonical durable SQL names; action_outbox is an older conceptual name.
- Source owner-role assignment wording conflicts with later single verified creator SRS/database model: transfers remain disabled, never role escalation.
- professional skills and original guides located in sibling repository. Its microservice/NATS/object-storage architecture and fixed AMD64 policy are superseded for this V1; no sibling files modified.

## Tests and benchmarks required

Every supported characteristic, enabled/disabled locks, strict precedence, text/caption entities, Unicode filters, boundaries, role expiry, VIP restrictions, Exempt selectivity, unknown policy rejection, snapshot wrong scope/hash/stale revisions, old reader retention, concurrent activation/evaluation, explicit counter failure, duplicate update stable counters. Benchmarks normalize/classify, Pin, permissions, filter matching, decision, full evaluation, concurrent evaluation; percentile baseline report with CPU/memory/allocation metadata.
