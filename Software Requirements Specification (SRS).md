# DigiAnti Group Manager

# Software Requirements Specification (SRS)

**Document ID:** TGM-SRS-001\
**Version:** 1.1 --- Current V1 Baseline\
**Status:** Current Product Requirements Specification\
**Supersedes:** Version 1.0 --- Minimal Functional Architecture\
**Language:** English\
**Product:** Telegram Group Management Bot\
**Implementation Language:** Go\
**Application Architecture:** Single-process modular monolith\
**Durable Business Store:** PostgreSQL\
**Runtime State and Shared Cache:** Redis\
**Deployment Reference:** `architecture.md`

------------------------------------------------------------------------

# 1. Purpose

This document defines the product-wide functional and non-functional
requirements for the Telegram Group Manager.

The objective is to deliver a working Telegram group-management and
moderation bot based on the documented DigiAnti command surface and
workflows.

The V1 product must prioritize:

1.  Correct and predictable product behavior.
2.  Complete implementation of the documented command surface.
3.  Correct group identity, role, and permission enforcement.
4.  Reliable message inspection and moderation.
5.  Durable storage of business configuration and records.
6.  Safe execution of Telegram API operations.
7.  Reliable temporary and scheduled operations.
8.  Maintainable Go implementation without unnecessary architectural
    complexity.

This document defines what the product must do and the conditions under
which its behavior is accepted. It does not replace the specialized
architecture, checker, database, or implementation documents listed in
Section 2.

# 2. Document Boundaries and Related Specifications

The project has five documents with separate responsibilities. Their
responsibilities must remain distinct.

  ------------------------------------------------------------------------------------------------
  Document                                         Owns                    Must not become the
                                                                           place for
  ------------------------------------------------ ----------------------- -----------------------
  `Software Requirements Specification (SRS).md`   Product-wide scope,     Detailed deployment
                                                   user-visible behavior,  topology, SQL schema
                                                   functional              definitions, checker
                                                   requirements,           algorithms, or agent
                                                   non-functional          task breakdowns
                                                   requirements, product   
                                                   acceptance criteria,    
                                                   and unresolved product  
                                                   behavior                

  `architecture.md`                                V1 runtime              Command-by-command
                                                   architecture,           product behavior or SQL
                                                   application and data    column definitions
                                                   components, container   
                                                   topology, networking,   
                                                   ingress, startup,       
                                                   recovery, and runtime   
                                                   snapshot lifecycle      

  `Content-Checker-Engine.md`                      Checker registry,       General product
                                                   message normalization   workflows, deployment
                                                   and classification,     configuration, or the
                                                   permission evaluation   complete database
                                                   within the checker,     schema
                                                   policy decisions,       
                                                   filter matching,        
                                                   checker performance,    
                                                   and checker-specific    
                                                   tests                   

  `database_schema.md`                             PostgreSQL schemas and  User-interface
                                                   entities, data          workflows, command help
                                                   ownership, Redis data   text, or the production
                                                   namespaces,             task sequence
                                                   relationships,          
                                                   constraints, indexes,   
                                                   transaction boundaries, 
                                                   retention, and          
                                                   migrations              

  `production_ready.md`                            Implementation tasks,   A second product
                                                   module ownership,       specification or a
                                                   dependencies, execution replacement
                                                   order, engineering      database/architecture
                                                   gates, test evidence,   design
                                                   release, and handoff    
                                                   procedure               
  ------------------------------------------------------------------------------------------------

This SRS intentionally refers to the other documents instead of
duplicating their detailed contents.

## 2.1 Current V1 Baseline

The following older statements from SRS Version 1.0 are superseded:

-   Telegram update reception is webhook-based, not the former
    long-polling proposal.
-   V1 includes PostgreSQL and Redis; Redis is not excluded.
-   The Go application uses runtime policy snapshots for normal checker
    policy and permission evaluation.
-   Redis is the shared, rebuildable runtime store for the runtime data
    assigned to it by `architecture.md` and `database_schema.md`.
-   Interactive workflow sessions are stored in Redis, not PostgreSQL.
-   PostgreSQL remains the authoritative store for durable business
    data.

The current runtime and deployment details are owned by
`architecture.md`. The exact persistent data model and Redis data
responsibilities are owned by `database_schema.md`.

## 2.2 Specification Boundaries

The SRS defines product behavior. It does not define:

-   Container ports, Docker networks, volume mounts, reverse-proxy
    configuration, or Compose service details.
-   PostgreSQL table definitions, column types, indexes, constraints, or
    migration SQL.
-   Redis key serialization, key prefixes, or exact TTL values.
-   The internal data structures or algorithms of individual checker
    functions.
-   Go package layout, internal interfaces, task IDs, agent assignments,
    or implementation waves.

Those details must be maintained in their designated project documents.

# 3. Product Overview

The Telegram Group Manager is a multi-group bot for configuring group
policies, managing members and permissions, inspecting messages,
applying moderation actions, and providing group-management utilities
through commands and private interactive workflows.

The application is a modular Go monolith. Its modules execute within one
application process and use explicit internal interfaces.

Each registered group has independent settings, permissions, filters,
moderation records, and supported engagement configuration.

The product integrates with the Telegram Bot API. A feature may only be
enabled when the required Telegram API capability and bot permissions
are available.

# 4. Scope

## 4.1 Included in V1

The V1 product includes:

-   Telegram bot setup and private main menu.
-   Group registration and group management.
-   Group and user identity handling.
-   Owner, Moderator, VIP, and Exempt permission concepts.
-   Moderator permission management through UPanel.
-   Message Checker Engine integration.
-   Message locks and restrictions.
-   Tabchi protection.
-   Anti-spam, AntiFlood, and message limits.
-   Warning, Ban, Mute, Silent, Kick, and related moderation actions.
-   User Panel and group settings.
-   Dynamic word filtering.
-   Welcome messages.
-   ForceAdd and ForceJoin.
-   Group and user statistics.
-   Auto-Answer.
-   Message and list cleanup.
-   Temporary roles, locks, and restrictions.
-   Fun and utility commands.
-   Inline-keyboard navigation and private interactive workflows.
-   Structured operational records and auditability for important
    administrative and moderation operations.

## 4.2 V1 Non-Goals

V1 does not require:

-   Independently deployed business microservices.
-   NATS, Kafka, or another message broker.
-   Kubernetes or Docker Swarm.
-   Distributed database deployment.
-   A separate service or container for each checker.
-   A separate Snapshot Builder service.
-   Object Storage as a mandatory dependency.
-   Redis as the authoritative store for durable business data.

The V1 deployment and infrastructure boundaries are defined in
`architecture.md` and `production_ready.md`.

# 5. Actors, Roles, and Authorization

## 5.1 Actors

  -----------------------------------------------------------------------
  Actor                               Description
  ----------------------------------- -----------------------------------
  Original Group Creator              The Telegram user verified as the
                                      original creator of a registered
                                      group

  Owner                               The application's highest group
                                      authority, derived from the
                                      verified original group creator

  Moderator                           A group-level application role with
                                      only the permissions granted to
                                      that moderator

  VIP                                 A non-administrative role that
                                      receives the documented VIP
                                      behavior

  Exempt User                         A regular user exempted from
                                      specifically documented
                                      requirements

  Regular Member                      A normal group member subject to
                                      applicable group policies

  Telegram Administrator              A Telegram-side administrative
                                      status, separate from application
                                      roles

  Bot                                 The Telegram bot identity acting
                                      within a registered group
  -----------------------------------------------------------------------

## 5.2 Owner

The Owner is the verified original Telegram group creator.

The Owner may:

-   Manage group settings.
-   Manage group users.
-   Manage Moderator permissions.
-   Manage VIP and Exempt assignments.
-   Configure moderation policies.
-   Perform other documented Owner-authorized operations.

The Owner identity must be based on the verified creator association. It
must not be confused with an ordinary promoted Moderator.

The exact behavior of `SetOwner` and `RemOwner` must not bypass the
single verified original-owner model. Their target and transfer
semantics remain an open product question until confirmed.

## 5.3 Moderator

A Moderator may:

-   Execute moderation operations granted through UPanel.
-   Change only the group settings for which permission has been
    granted.
-   Restrict or manage users only within the assigned permission
    boundary.

A Moderator must not:

-   Grant themselves additional permissions.
-   Exceed the permissions assigned by the Owner.
-   Use ordinary promotion or demotion operations to create an Owner.
-   Perform an administrative operation in a group outside the
    authorization context.

## 5.4 VIP

VIP is a non-administrative role.

-   VIP users may access the documented entertainment and utility
    functionality.
-   Normal bot locks do not affect VIP users unless a specific
    restriction is configured through UPanel.
-   VIP status does not grant group-management or administrative
    permissions.

## 5.5 Exempt

Exempt is not an administrative role.

-   Exempt users remain subject to normal message locks.
-   Exempt users may bypass ForceAdd, ForceJoin, and Limit as
    documented.
-   Exemptions must be feature-specific and group-scoped.
-   Exempt status must not silently grant unrelated privileges.

## 5.6 Authorization Requirements

Every administrative command and interactive action must be authorized
before execution.

Authorization must consider:

1.  Telegram user identity.
2.  The target group and current command context.
3.  The user's application role.
4.  Moderator permissions.
5.  UPanel-specific user restrictions.
6.  Feature-specific exemptions.
7.  Required Telegram administrator capabilities.
8.  The command's required authority.

Telegram administrator status and internal application permissions must
remain separate concepts.

A user must not gain authority merely by supplying a group ID or by
starting a private interactive session.

# 6. Primary Product Workflows

## 6.1 Bot and Group Registration

The documented registration workflow is:

1.  Add the bot to a Telegram supergroup.
2.  Promote the bot to Telegram administrator with the capabilities
    required by the intended features.
3.  Execute `gpid` inside the group.
4.  Obtain the numerical group ID.
5.  Submit that group ID to the bot privately.
6.  Verify that the sender is the original Telegram group creator.
7.  Register the bot/group relationship and present the registered group
    for management.

Requirements:

-   Knowing a numerical group ID is not sufficient to register a group.
-   The registering user must be verified as the original creator.
-   The application must inspect the bot's available Telegram
    capabilities.
-   Missing Telegram permissions must be reported clearly.
-   Group configuration and user permissions must remain isolated from
    other registered groups.

## 6.2 Telegram Update Processing

The application receives Telegram updates through the webhook
integration defined by `architecture.md`.

The product must handle relevant update types:

-   New messages.
-   Edited messages.
-   Callback queries.
-   New chat members.
-   Members leaving a group.
-   Bot membership and administrator changes.
-   Pinned-message updates.
-   Relevant Telegram service messages.

Requirements:

-   The webhook request must be validated, including its configured
    secret token.
-   An update must be durably accepted before the application
    acknowledges successful receipt.
-   Duplicate Telegram deliveries must not cause duplicate business
    operations.
-   Failed processing must be recoverable according to the
    update-processing policy.
-   Unsupported update types may be safely ignored.
-   The application must not report successful processing when durable
    acceptance has failed.

The durable inbox, update identity, and processing-state model are
defined in `database_schema.md`.

## 6.3 Command Processing

All commands must pass through the shared Command Engine.

The Command Engine must:

-   Identify the command and its arguments.
-   Resolve the target group and user context.
-   Validate the command syntax and arguments.
-   Invoke Authorization before performing administrative work.
-   Dispatch the command to the responsible product capability.
-   Return a truthful result to the user.
-   Record important administrative outcomes.
-   Reject unsupported or unauthorized operations without applying side
    effects.

Commands must not bypass the shared authorization path through
callbacks, private menus, or alternate entry points.

## 6.4 Moderation Processing

For a group message, the product must:

1.  Identify the group and sender.
2.  Resolve the applicable role, permissions, and exemptions.
3.  Evaluate the message against the active group policy.
4.  Determine the applicable moderation decision.
5.  Execute the required Telegram action through the shared Action
    Executor.
6.  Record the relevant outcome.

The detailed message-normalization, checker-registry, policy-evaluation,
and decision rules belong in `Content-Checker-Engine.md`.

# 7. Functional Requirements

## 7.1 Group and Member Management

The application must:

-   Register and manage multiple Telegram groups.
-   Keep each group's settings independent.
-   Maintain the known identity and membership state of users in each
    group.
-   Distinguish Telegram membership and administrator status from
    application roles.
-   Support member join, leave, promotion, demotion, restriction, and
    unrestriction events where Telegram provides the required update.
-   Resolve command targets from a replied-to message, username,
    mention, or numeric Telegram user ID where supported.
-   Verify a resolved target as a Telegram user before changing
    permissions or applying moderation.
-   Preserve group isolation for every member-management operation.

## 7.2 Command Surface

The documented command surface must be represented in the application's
canonical command catalog.

The command list below preserves the product-level command names and
workflows from the initial SRS. Exact parsing, aliases, authorization
mappings, and response contracts must be maintained in the command
implementation and its tests.

### 7.2.1 Group Settings and Locks

**Message Limit**

``` text
Limit On
Limit Off
LimitCount 5
LimitTime 60
```

The application must track message activity against the configured limit
and apply the configured limit behavior. Exempt users bypass this
restriction.

**Media Lock**

``` text
Lock Media
UnLock Media

Lock Media 2 d
UnLock Media

Lock TMedia 15
UnLock TMedia
```

Supported duration units:

``` text
minutes
hours
days
m
h
d
```

Timed media locks must expire automatically. Temporary media mode must
delete sent media after the configured duration.

**Strict Mode**

``` text
Strict On
Strict Off

StrictMode Mute
StrictMode Ban
StrictMode Warn

StrictMute 30

Lock Strict Link
UnLock Strict Link
```

Strict mode must associate configured message types with the selected
punishment behavior.

The documented message types include:

-   Link.
-   Forward.
-   Sticker.
-   Animated Sticker.
-   Voice.
-   Audio.
-   Photo.
-   Selfie Video.
-   GIF.
-   English.
-   Username.

The source documentation mentions four Strict modes but explicitly lists
only three punishment modes. This remains an open question.

**Administrator Management**

``` text
AddAdmin
RemAdmin
AdminList
```

The exact distinction between Telegram administrator promotion and
internal delegated administration must be confirmed before a command
changes Telegram-side privileges.

**Character Limit**

``` text
SetMaxChar 150
SetMinChar 10
UnLock Char
```

Messages outside the configured character boundaries must be handled
according to the group's policy.

**Automatic Group Lock**

``` text
SetAutoLock
RemAutoLock
AutoLockStatus
```

The product must support the five timed/daily modes described by the
source documentation. Exact mode syntax and recurrence details remain
open.

**Group Lock**

``` text
Lock Group
Lock Group 7 h
UnLock Group
```

Supported duration units:

``` text
minutes
hours
days
m
h
d
```

A temporary group lock must preserve enough of the prior Telegram
permission state to restore the previous state when the lock expires.

**AntiFlood**

``` text
Flood On
Flood Off

FloodMode Mute
FloodMode Ban
FloodMode Warn
FloodMode TMute

FloodCount 10
```

The product must track consecutive messages and apply the configured
action. The documented example uses a threshold of 10 messages within 3
seconds. Counter storage and atomic runtime behavior are governed by
`architecture.md` and `database_schema.md`.

## 7.3 Content Checker

The product must support all checker types in the canonical registry
maintained by `Content-Checker-Engine.md`.

Requirements:

-   Each group must have independent checker configuration.
-   Static checker definitions must remain distinct from dynamic group
    policy.
-   Authorized commands must be able to enable, disable, and configure
    supported checker policies.
-   Checker decisions must use the applicable group and user
    permissions.
-   A checker violation must result in the action configured for that
    policy.
-   The application must not claim that a Telegram moderation action
    succeeded when Telegram rejected it.
-   Policy changes must become active without requiring an application
    restart.
-   Normal policy and permission evaluation must use the active
    in-process runtime policy representation rather than querying
    PostgreSQL or Redis for every message.

The full checker list, message classification, filter-matching rules,
decision precedence, and checker-specific acceptance tests belong only
in `Content-Checker-Engine.md`.

## 7.4 Warning and Punishment Management

### Warning

``` text
Warn
RemWarn
RemWarns

SetWarn 5
SetWarnBan
SetWarnMute

WarnList
Clean WarnList
```

Requirements:

-   Store warning records by group and user.
-   Apply the configured punishment when the warning threshold is
    exceeded.
-   Support listing and authorized cleanup of warning records.
-   Keep warning records isolated between groups.

### Ban

``` text
Ban
UnBan
BanList
Clean BanList
```

Requirements:

-   Ban a current group member.
-   Ban a user who is not currently present when the Telegram API and
    available identity data permit it.
-   Maintain the application's group ban/restriction record.
-   Reapply a persistent ban if the user rejoins, where Telegram permits
    it.
-   Support unban and authorized list cleanup.

### Silent

``` text
Silent
UnSilent
SilentList
Clean SilentList
```

Support persistent silence restrictions and their authorized removal.

### Kick

``` text
Kick
UnKick
```

Support member removal and the corresponding release operation where
supported.

### Temporary Mute

``` text
Mute 5
Mute 5 h
UnMute
```

Supported units:

``` text
minutes
hours (h)
days (d)
weeks (w)
```

Temporary restrictions must expire automatically and must be recoverable
after an application restart.

### Ban+

``` text
Ban+
```

Requirements:

-   Only the Owner may execute it.
-   It must be used as a reply to a message.
-   It bans the replied-to user.
-   It deletes the replied-to message.
-   It deletes the command sender's message.
-   It does not send a bot confirmation message.

## 7.5 User Roles and Lists

### Owner

``` text
SetOwner
RemOwner
OwnerList
Clean OwnerList
```

The Owner identity remains tied to the verified original group creator.
The exact behavior of these commands must be resolved without
introducing an ordinary assignable Owner role that conflicts with the
database ownership model.

### Moderator

``` text
Promote
Demote
ModList
Clean ModList
SetTempMod 10m
```

Temporary Moderator durations support:

``` text
m
h
d
w
```

If no unit is supplied, minutes are the default.

### VIP

``` text
SetVIP
RemVIP
VIPList
Clean VIPList
SetTempVIP 10h
```

Temporary VIP durations support:

``` text
m
h
d
w
```

If no unit is supplied, minutes are the default.

### Exempt

``` text
Exempt
RemExempt
ExemptList
Clean ExemptList
```

The application must support the documented feature-specific exemptions
without turning Exempt into an administrative role.

## 7.6 UPanel and User-Specific Permissions

UPanel must allow the Owner to inspect and manage the permissions
granted to each Moderator.

It must support:

-   Per-Moderator permission configuration.
-   User-specific permission restrictions.
-   VIP-specific restrictions where documented.
-   Enforcement of the configured permissions by commands and the
    Checker Engine.

The exact visual layout and complete permission catalogue are not
available in the supplied product specification. The application must
not invent claims about the original panel's undocumented controls. The
permission vocabulary and persistence model are defined in the
specialized documents.

## 7.7 Cleanup and Automatic Cleanup

The application must support:

``` text
Del <count>

SetAutoClean
RemAutoClean
AutoClean Stats

Clean WarnList
Clean BanList
Clean SilentList
Clean FilterList

Clean OwnerList
Clean ModList
Clean ExemptList
Clean VipList

Clean Nicknames
Clean RestrictList
Clean BlockList

Clean Fake
Clean Bots
Clean DeleteList
```

Requirements:

-   `Del <count>` deletes the requested number of eligible messages.
-   The documented message-clean operation is limited to messages from
    the last 48 hours.
-   Up to five automatic cleanup schedules must be supported.
-   Cleanup operations must be authorized.
-   Cleanup must be scoped to the selected group.
-   The application must verify the relevant Telegram capability and
    must not claim success if Telegram rejects the operation.
-   Member-inventory cleanup must only be offered where the required
    member information can be obtained through supported Telegram
    capabilities.

## 7.8 Word Filtering

Commands:

``` text
AddFilter <word>
FilterWarn <word>
FilterBan <word>
FilterMute <word>

RemFilter <word>
FilterList
Clean FilterList

Filter
Panel PV
```

Supported actions:

  Command        Required behavior
  -------------- -------------------------------------------------
  `AddFilter`    Delete a matching message
  `FilterWarn`   Delete the matching message and warn its sender
  `FilterBan`    Delete the matching message and ban its sender
  `FilterMute`   Delete the matching message and mute its sender

Interactive behavior:

-   `Filter` starts a multi-word filtering session.
-   During the session, submitted words are added to the group's filter
    list.
-   `Panel PV` provides a private workflow for managing the Filter List.
-   Filter configuration is group-scoped.
-   Filter changes must affect subsequent message evaluation without an
    application restart.

Exact normalization, matching semantics, duplicate handling, and filter
compilation belong in `Content-Checker-Engine.md`.

## 7.9 Welcome Messages

Commands:

``` text
Welcome on
Welcome off

SetWelcome
GetWelcome
ReSetWelcome

SetWelcomeTime 30
SetWelcomeMedia
```

Requirements:

-   Send a welcome message when a new member joins, when enabled.
-   Support custom text and media.
-   Support the following documented variables:

  Variable        Meaning
  --------------- ------------------------
  `!mention`      Mention the new member
  `!firstname`    First name
  `!lastname`     Last name
  `!username`     Username
  `!userid`       Telegram user ID
  `!grouplink`    Group link
  `!grouprules`   Group rules
  `!groupname`    Group name
  `!date`         Current date
  `!time`         Current time
  `!emoji`        Random friendly emoji

-   Support automatic deletion of welcome messages after the configured
    interval.

## 7.10 ForceAdd

Commands:

``` text
ForceAdd on
ForceAdd off

SetForceAdd 3

ForceAddTime 30
ForceAddTime off

SetForceAddText
DelForceAddText

ForceAddStatus All
ForceAddStatus New

CleanForceAdd
```

Requirements:

-   Track how many users each member has added.
-   Configure the required number of additions.
-   Support applying the requirement to all members or new members.
-   Restrict messaging until the configured requirement is satisfied.
-   Allow Exempt users to bypass ForceAdd.
-   Support custom notification text.
-   Support automatic deletion of ForceAdd notifications.
-   Allow authorized cleanup of accumulated progress.

Supported message variables:

``` text
!needadd
!remainadd
!useradd
```

The exact meaning of `!remainadd` remains unresolved because the source
formula is ambiguous.

## 7.11 ForceJoin

Commands:

``` text
ForceJoin on
ForceJoin off

SetForceJoinText
DelForceJoinText

ForceJoinStatus
```

Requirements:

-   Configure the required channels or groups.
-   Check membership before allowing normal messaging when ForceJoin is
    enabled.
-   Support public and private destinations where Telegram membership
    checks permit.
-   Support custom notification text.
-   Allow Exempt users to bypass ForceJoin.
-   Verify destination membership through Telegram.
-   Require the bot to have the Telegram permissions needed to perform
    the membership check.

The destination-configuration workflow is not fully specified and
remains an open question.

## 7.12 Statistics

Commands:

``` text
Stats
AddStats
RankStats

Stats 30

TotalStats
WeeklyStats
UserStats

SetAutoStats
RemAutoStats
StatsStatus
```

Requirements:

-   Track group message activity.
-   Track member additions where observable.
-   Provide group statistics.
-   Provide ranking statistics.
-   Provide total and weekly reports.
-   Support date-range reports.
-   Support individual user statistics.
-   Support automatic scheduled reports.
-   `UserStats` is invoked by replying to a user's message and reports
    the documented seven-day statistics.

Exact metric definitions and calculation rules must be documented before
the corresponding statistic is presented as authoritative.

## 7.13 Auto-Answer

Commands:

``` text
SetAnswer
AnswerList
Clean AnswerList
```

Documented workflow:

1.  Send `SetAnswer` in the group.
2.  Continue in the bot's private chat.
3.  Select the target audience:
    -   All Users.
    -   Promoted Only.
    -   Owners Only.
4.  Submit the trigger word or phrase.
5.  Submit the response text or media.

Requirements:

-   Support text and media responses.
-   Support up to 20 responses for one trigger.
-   Select an eligible response randomly.
-   Support cooldowns to prevent repeated automated replies.
-   Support listing and authorized cleanup.
-   Keep configured answers group-scoped.
-   Store runtime cooldown state in Redis as defined by
    `database_schema.md`.

Supported media includes:

-   Photo.
-   Video.
-   Voice.
-   Audio.
-   GIF.
-   Sticker.
-   File.
-   Video Note.

## 7.14 Private Bot Interface

### Main Menu

The private `/start` command opens the main menu.

The menu must provide:

-   Support Group.
-   Group Settings.
-   Add Bot to Group.
-   Language Selection.
-   Bot Guide.

### Group Setup

The private interface must support the documented group registration
workflow in Section 6.1.

### Help Menu

The Help menu must provide navigation for:

-   Locks.
-   Tabchis.
-   Settings.
-   Punishing.
-   User Panel.
-   Promote & Demoting.
-   Clearing.
-   Filter Words.
-   Greeting.
-   ForceAdd.
-   Statistics.
-   ForceJoin.
-   Auto-Answer.
-   Fun & Utilize.
-   Original DigiAnti information.

Each help category must open its corresponding help section. Each help
section must provide a Back action.

### Language Selection

The original menu lists:

-   Persian.
-   English.
-   Uzbek.
-   Arabic.
-   Turkish.
-   Russian.
-   Hindi.
-   Kurdish (Sorani).
-   Indonesian.
-   Simplified Chinese.
-   Spanish.
-   Urdu.

The supplied guide content is English only. V1 must not present
untranslated help content as available. English is the initial supported
help language until translated content is supplied.

## 7.15 Fun and Utility Commands

The application must register and support the documented commands below,
subject to the availability of an appropriate external provider or
Telegram capability.

  Feature           Command                Behavior
  ----------------- ---------------------- --------------------------------------------
  Font              `font <text>`          Convert text to decorative fonts
  News              `news`                 Retrieve latest news
  Echo              `echo <text>`          Reply-based message repetition
  Time              `time`                 Current time and date
  Calendar          `date`                 Current month calendar and events
  Bio               `bio [word]`           Random bio text
  Fortune           `fortune telling`      Fortune response
  Poem              `poem [word]`          Random or keyword-based poem
  Joke              `joke`                 Random joke
  Azan              `azan <city>`          Prayer times
  Currency          `currency`             Currency, gold, and digital-currency rates
  ID                `id`                   User profile lookup
  Translate         `tr <language>`        Translate a replied-to message
  Information       `info`                 User information
  Join date         `JoinDate`             User join date
  Nickname          `Nickname`             Read nickname
  Set nickname      `SetNickname <name>`   Set nickname
  Delete nickname   `DelNickname`          Delete nickname
  Nickname list     `NicknameList`         List nicknames
  Tag               `Tag`                  Tag users
  ASL               `Asl`                  Get ASL
  My ASL            `MyAsl`                Get own ASL
  Set ASL           `SetAsl`               Save ASL
  Delete ASL        `DelAsl`               Delete ASL
  Global ASL        `SetGlobalAsl`         Set global ASL
  Rules             `Rules`                Get group rules
  Set rules         `SetRules`             Set group rules
  Delete rules      `DelRules`             Delete group rules
  Meaning           `getmeans <word>`      Word meaning
  Profile picture   `getpro [index]`       Retrieve profile pictures
  Group link        `Link`                 Get stored group link
  Set link          `SetLink`              Save group link
  Delete link       `DelLink`              Delete stored group link
  Create link       `CreateLink`           Create invitation link
  Pin               `Pin [minutes]`        Pin replied-to message
  Unpin             `Unpin`                Unpin replied-to message
  Weather           `Weather <city>`       Weather conditions
  Set photo         `SetPhoto`             Change group photo

Additional sticker commands:

``` text
AddSticker
DelSticker
CreatePack
DelPack
PackList
ToPhoto
ToSticker
ToGIF
```

Sticker operations must support the documented reply-based workflows.

Translation language codes:

``` text
fa
en
ar
ru
es
tr
az
ku
hy
```

External provider APIs are not specified in the current product sources.
Integrations must use replaceable application interfaces. The
application must not claim that an external utility is available until
its provider is configured and tested.

# 8. Interactive Workflow Sessions

Interactive workflows are required for:

-   UPanel.
-   Filter.
-   Panel PV.
-   Auto-Answer.
-   Private group settings.

Requirements:

1.  The application must store active interactive session state in
    Redis.
2.  Interactive session state must not be stored in PostgreSQL as a
    separate authoritative business-data record.
3.  Redis session state is runtime workflow state, not the authoritative
    copy of completed group settings, permissions, filters, or
    Auto-Answer configuration.
4.  When a workflow successfully changes durable product configuration,
    the resulting configuration must be committed to PostgreSQL through
    the relevant product operation.
5.  Session handling must bind the workflow to its intended user and
    group/private-chat context.
6.  A session must not allow one user to continue or modify another
    user's workflow.
7.  Invalid, unauthorized, or out-of-context input must not advance or
    commit the workflow.
8.  Session key format, expiry/TTL, and Redis serialization belong in
    the Redis implementation contract in `database_schema.md`; they are
    not defined in this SRS.

# 9. Data and Runtime Responsibility Requirements

This section states product-level data responsibilities only. The exact
schemas, entities, relationships, Redis namespaces, and constraints are
defined in `database_schema.md`.

## 9.1 PostgreSQL

PostgreSQL is the authoritative source for durable business data,
including:

-   Bot and group identity.
-   Group membership and application roles.
-   Permissions and user-specific overrides.
-   Group moderation configuration and dynamic filters.
-   Warning and moderation records.
-   Durable Telegram update intake records.
-   Durable Telegram action work and attempt history.
-   Policy revision and publication intent.
-   Welcome, ForceAdd, ForceJoin, and Auto-Answer configuration.
-   Scheduled operations and execution history.
-   Statistics and required audit records.
-   Durable user and group profile data.

## 9.2 Redis

Redis is the shared, rebuildable runtime store. In V1 it is used for the
runtime data assigned to it by `architecture.md` and
`database_schema.md`, including:

-   Runtime policy payloads and active revision references.
-   Flood and Message Limit counters.
-   Auto-Answer cooldowns.
-   Interactive workflow sessions.
-   Temporary runtime state and policy-change notifications.

Redis must not become the only authoritative copy of durable business
configuration or records.

**Interactive workflow sessions belong in Redis.** The old SRS Version
1.0 statement that stored these sessions in PostgreSQL is obsolete and
must not be used for implementation.

## 9.3 Go Process Memory

The Go application maintains the active immutable runtime policy
representation used by the normal Content Checker hot path.

The SRS requires correct product behavior and timely policy activation.
Snapshot construction, revision publication, reconciliation, and atomic
replacement are specified in `architecture.md` and the checker-specific
document.

## 9.4 Runtime Evaluation and Policy Updates

-   Normal checker policy and permission evaluation must not perform a
    PostgreSQL or Redis network lookup for every message.
-   Flood and Message Limit counters use Redis atomic operations as
    assigned by the current V1 data model.
-   Durable policy changes must be committed to PostgreSQL before
    runtime publication.
-   A policy must not be reported as active before the application has
    activated the corresponding complete runtime revision.
-   Redis failure must not corrupt PostgreSQL or invalidate an already
    loaded valid in-memory policy.
-   When a required Redis-backed stateful check cannot be performed, the
    application must not fabricate a successful counter result.

The detailed failure and recovery behavior is defined in
`architecture.md`, `database_schema.md`, and
`Content-Checker-Engine.md`.

## 9.5 Scheduled Operations and Temporary State

Temporary roles, restrictions, scheduled locks, automatic cleanup, and
recurring reports must be recoverable after an application restart.

Durable schedules and their execution history belong in PostgreSQL.
Redis is not the authoritative store for scheduled business operations.

## 9.6 Telegram Media

Where Telegram provides a reusable `file_id`, the application should
retain that identifier and the required metadata instead of introducing
a separate object-storage dependency.

Temporary local media files used for transformations must be cleaned up.

# 10. Security, Privacy, and Audit Requirements

The application must:

1.  Never expose the Telegram bot token or webhook secret in logs,
    user-facing errors, or source control.
2.  Retrieve bot credentials through the approved secret-storage
    mechanism.
3.  Validate incoming webhook requests.
4.  Verify group ownership before registration.
5.  Enforce authorization on every administrative command and
    interactive action.
6.  Prevent unauthorized Owner or Moderator privilege escalation.
7.  Prevent cross-group access to settings, members, moderation records,
    filters, and sessions.
8.  Validate command arguments and resolved user targets.
9.  Bind interactive sessions to the initiating user and intended
    context.
10. Verify required Telegram capabilities before attempting moderation
    or group-management operations.
11. Use parameterized SQL through the approved persistence layer.
12. Record important administrative changes and moderation outcomes.
13. Avoid logging unnecessary private message content or sensitive user
    information.
14. Allow users to delete their own ASL information through the
    documented operation.
15. Apply the documented retention and cleanup rules to stored data.

The exact database roles, secret handling, audit schema, and tenant
constraints are defined in the specialized documents.

# 11. Non-Functional Requirements

## 11.1 Performance

-   The application must support concurrent update processing within
    bounded application resources.
-   The normal checker policy and permission path must use the active
    in-memory runtime policy representation.
-   Normal message evaluation must not query PostgreSQL or Redis for
    ordinary policy and permission data.
-   Redis operations for stateful counters must be atomic and bounded.
-   Message processing must not be blocked by unnecessary external
    service calls.
-   Performance targets must be established from measured workload and
    deployment tests; no unsupported throughput guarantee is introduced
    by this SRS.

## 11.2 Consistency

-   Each message evaluation must use one internally consistent policy
    view.
-   A partially prepared policy must not be exposed as active.
-   Concurrent policy changes and message evaluations must not result in
    mixed policy state within one evaluation.
-   Group-scoped data must not leak between tenants.
-   Duplicate Telegram updates must not create duplicate business
    effects.

## 11.3 Reliability and Recovery

-   Durable business data must remain in PostgreSQL.
-   The application must recover durable pending work after process
    restart.
-   Scheduled operations must not be lost because an in-memory timer was
    lost.
-   Telegram actions requiring retry must be tracked durably.
-   An ambiguous Telegram API timeout must not be reported as success or
    cause a blind duplicate non-idempotent action.
-   Redis failure must not corrupt PostgreSQL or invalidate an already
    loaded valid policy snapshot.
-   A cold application start must be able to rebuild its runtime policy
    representation from authoritative data.
-   The application must distinguish healthy, unready, and degraded
    dependency states.

## 11.4 Security and Tenant Isolation

-   Every group-specific operation must be scoped to the intended bot
    and group.
-   Authorization must be performed server-side.
-   Database access must follow the ownership and access rules in
    `database_schema.md`.
-   PostgreSQL and Redis must remain private infrastructure dependencies
    as specified in `architecture.md`.
-   Sensitive credentials must be supplied outside source-controlled
    application configuration.

## 11.5 Maintainability

-   The application must remain a modular Go monolith for V1.
-   Product modules must communicate through internal interfaces rather
    than independent network services.
-   Command handling and message checking must remain separate logical
    responsibilities.
-   Static checker definitions must remain separate from group-specific
    policy.
-   Product behavior must be testable without depending on live Telegram
    side effects.

## 11.6 Observability

The application must provide structured logs and operational signals
for:

-   Update intake and processing failures.
-   Command execution failures.
-   Authorization denials.
-   Checker decisions and execution failures.
-   Telegram action failures and retries.
-   Scheduler execution failures.
-   PostgreSQL and Redis dependency health.
-   Policy activation and degraded runtime state.

Logs must include useful correlation context without exposing secrets or
unnecessary message content.

Exact metric names, dashboards, alert rules, and logging implementation
conventions belong in `production_ready.md` and the relevant engineering
references.

## 11.7 Telegram API Compatibility

A product feature must only be considered supported when the required
Telegram Bot API operation is available to the bot and the bot has the
required permissions.

The application must report missing capabilities and API failures
truthfully. It must not simulate success for an operation that Telegram
did not perform.

# 12. Product Acceptance Criteria

The V1 product must pass the following acceptance scenarios.

  -----------------------------------------------------------------------
  ID                      Scenario                Acceptance result
  ----------------------- ----------------------- -----------------------
  AC-01                   Register a group        The original Telegram
                                                  creator completes the
                                                  documented `gpid` and
                                                  private-registration
                                                  workflow; the group is
                                                  registered only after
                                                  verification.

  AC-02                   Reject unauthorized     A user who is not the
                          registration            original creator cannot
                                                  register the group
                                                  merely by submitting
                                                  its numerical ID.

  AC-03                   Verify bot capabilities Missing Telegram
                                                  administrator
                                                  permissions are
                                                  reported before
                                                  dependent features are
                                                  treated as operational.

  AC-04                   Receive Telegram        Valid webhook updates
                          updates                 are accepted durably
                                                  before successful
                                                  acknowledgement.

  AC-05                   Deduplicate updates     Re-delivery of the same
                                                  Telegram update does
                                                  not duplicate its
                                                  business operation.

  AC-06                   Isolate groups          A policy, permission,
                                                  filter, or moderation
                                                  change in one group
                                                  does not change another
                                                  group.

  AC-07                   Enforce Moderator       A Moderator without the
                          permissions             required UPanel
                                                  permission cannot
                                                  execute the
                                                  corresponding
                                                  administrative
                                                  operation.

  AC-08                   Enforce Owner authority Only the verified Owner
                                                  can perform Owner-only
                                                  operations and manage
                                                  Moderator permissions.

  AC-09                   Enforce VIP behavior    VIP users receive the
                                                  documented VIP lock
                                                  behavior, subject to
                                                  explicit UPanel
                                                  restrictions.

  AC-10                   Enforce Exempt behavior Exempt users remain
                                                  subject to ordinary
                                                  locks but bypass the
                                                  documented ForceAdd,
                                                  ForceJoin, and Limit
                                                  checks.

  AC-11                   Apply checker policies  An enabled checker
                                                  applies its configured
                                                  action to a matching
                                                  violation; a disabled
                                                  checker does not apply
                                                  that rule.

  AC-12                   Update policy at        An authorized policy
                          runtime                 change becomes active
                                                  without an application
                                                  restart and without
                                                  exposing a partial
                                                  policy.

  AC-13                   Apply word filters      Each documented filter
                                                  action is applied to
                                                  matching messages in
                                                  the correct group.

  AC-14                   Apply Flood and Limit   Counters are scoped to
                                                  the relevant bot,
                                                  group, and user;
                                                  required counter
                                                  operations are atomic
                                                  and Redis-backed.

  AC-15                   Store interactive       UPanel, Filter, Panel
                          sessions                PV, Auto-Answer, and
                                                  private group-settings
                                                  session state is stored
                                                  in Redis, not
                                                  PostgreSQL.

  AC-16                   Complete an interactive Only the initiating
                          workflow                user and intended
                                                  context can advance the
                                                  workflow; successful
                                                  configuration changes
                                                  are persisted as
                                                  durable business data.

  AC-17                   Expire temporary        Temporary roles,
                          operations              restrictions, and locks
                                                  expire as configured,
                                                  including after an
                                                  application restart.

  AC-18                   Restore Group Lock      When a temporary Group
                          state                   Lock expires, the prior
                                                  supported Telegram
                                                  permission state is
                                                  restored.

  AC-19                   Execute Telegram        Telegram API failures
                          actions safely          are recorded
                                                  truthfully; ambiguous
                                                  outcomes are not
                                                  falsely marked
                                                  successful or blindly
                                                  repeated.

  AC-20                   Recover scheduled work  Pending scheduled
                                                  operations are
                                                  recovered and duplicate
                                                  execution of the same
                                                  logical occurrence is
                                                  prevented.

  AC-21                   Run Auto-Answer         Eligible responses are
                                                  selected according to
                                                  the configured audience
                                                  and cooldown behavior.

  AC-22                   Enforce cleanup scope   Cleanup affects only
                                                  the selected group and
                                                  only operations
                                                  permitted by Telegram.

  AC-23                   Handle Redis failure    PostgreSQL remains
                                                  intact; the last valid
                                                  in-memory policy
                                                  remains usable;
                                                  Redis-dependent
                                                  stateful checks are not
                                                  fabricated as
                                                  successful.

  AC-24                   Handle PostgreSQL       The application does
                          failure                 not make new
                                                  policy-dependent
                                                  moderation decisions
                                                  from unverified or
                                                  guessed configuration.

  AC-25                   Use the private         `/start`, documented
                          interface               menus, help navigation,
                                                  and Back actions work
                                                  for the supported
                                                  interface language.

  AC-26                   Record administrative   Important
                          outcomes                administrative and
                                                  moderation operations
                                                  produce the required
                                                  audit and operational
                                                  records.
  -----------------------------------------------------------------------

# 13. Open Product Questions

The following behaviors are not sufficiently defined in the current
product sources. They must not be silently invented or presented as
confirmed DigiAnti behavior.

  ------------------------------------------------------------------------------
  ID                      Issue                   Required clarification
  ----------------------- ----------------------- ------------------------------
  OQ-01                   `AddAdmin`              Does it grant Telegram
                                                  administrator status or
                                                  internal bot permissions?

  OQ-02                   UPanel                  The exact user permission
                                                  controls and original panel
                                                  layout are unavailable.

  OQ-03                   Strict modes            Four modes are mentioned, but
                                                  only three punishment modes
                                                  are listed.

  OQ-04                   `SetAutoLock`           Five modes are mentioned
                                                  without exact syntax or
                                                  schedule definitions.

  OQ-05                   ForceJoin               The destination-configuration
                                                  workflow is missing.

  OQ-06                   ForceAdd                Exact user-add attribution and
                                                  verification rules are
                                                  missing.

  OQ-07                   Tabchi                  Exact detection rules and
                                                  thresholds are not specified.

  OQ-08                   AutoClean               Exact schedule syntax is
                                                  missing.

  OQ-09                   AutoStats               Exact schedule syntax is
                                                  missing.

  OQ-10                   Statistics              Exact metrics and calculation
                                                  rules are not completely
                                                  defined.

  OQ-11                   Moderator               The complete UPanel permission
                                                  catalogue is missing.

  OQ-12                   Temporary Moderator     The source mentions removing a
                                                  temporary VIP in the temporary
                                                  Moderator section; the wording
                                                  appears inconsistent.

  OQ-13                   Emoji                   Exact Unicode and
                                                  animated-emoji classification
                                                  rules are not specified.
                                                  Detailed checker semantics
                                                  remain in
                                                  `Content-Checker-Engine.md`.

  OQ-14                   External utilities      Provider APIs for news,
                                                  weather, currency,
                                                  translation, prayer times, and
                                                  dictionary services are
                                                  unspecified.

  OQ-15                   Auto-Answer             Exact cooldown configuration
                                                  syntax is not specified.

  OQ-16                   Membership cleanup      The reliable member-inventory
                                                  mechanism for cleaning fake,
                                                  deleted, and non-admin bot
                                                  accounts must be verified
                                                  against Telegram API
                                                  capabilities.

  OQ-17                   Language                The menu lists 12 languages,
                                                  but supplied help content is
                                                  English only.

  OQ-18                   Group Settings UI       The original group-specific
                                                  settings panel was not
                                                  accessible during
                                                  documentation capture.

  OQ-19                   Owner commands          The exact target and transfer
                                                  semantics of `SetOwner` and
                                                  `RemOwner` must be reconciled
                                                  with the database model of one
                                                  verified original group
                                                  creator.

  OQ-20                   `!remainadd`            The exact calculation
                                                  represented by this ForceAdd
                                                  variable is ambiguous.

  OQ-21                   Filter session          The exact command or
                          completion              interaction that ends a
                                                  multi-word `Filter` session is
                                                  not specified.
  ------------------------------------------------------------------------------

For V1, implementation may proceed on well-defined requirements. A
feature whose essential behavior is unresolved must use a conservative
documented default or remain disabled until the required product
decision is available.

Checker-specific open decisions, such as detailed filter matching and
simultaneous-violation precedence, remain in `Content-Checker-Engine.md`
and must not be duplicated here.

# 14. V1 Definition of Done

The product-wide V1 is acceptable when:

-   All in-scope product capabilities are represented in the canonical
    command and workflow catalog.
-   Group registration verifies the original creator.
-   Group identity, membership, roles, and permissions are correctly
    isolated.
-   Administrative commands and interactive actions use the shared
    authorization path.
-   The Content Checker Engine implements the checker requirements in
    its dedicated specification.
-   Group policies and filters can be changed without restarting the
    application.
-   Telegram updates are durably accepted and deduplicated.
-   Moderation actions are executed through the shared Action Executor
    with truthful failure handling.
-   Temporary and recurring operations are durable and recoverable.
-   Interactive workflow sessions use Redis.
-   Durable business configuration and records remain authoritative in
    PostgreSQL.
-   Redis remains rebuildable and non-authoritative.
-   The application meets the security, privacy, observability, and
    reliability requirements in this SRS and the specialized documents.
-   Unit, integration, authorization, tenant-isolation, recovery,
    concurrency, and performance tests pass.
-   The complete application is validated against the approved V1
    architecture and production execution plan.

# 15. Final Product Objective

Deliver a working DigiAnti-style Telegram Group Manager with the
documented group-registration workflow, roles and permissions, command
surface, message checking, moderation, group settings, private
interface, and scheduled operations.

The V1 implementation must remain a deliberately simple modular Go
application.

PostgreSQL owns durable business data. Redis owns the shared rebuildable
runtime state assigned to it, including interactive workflow sessions.
The Go process uses its active runtime policy representation for normal
checker evaluation.

Detailed deployment decisions belong in `architecture.md`; checker
internals belong in `Content-Checker-Engine.md`; data structures belong
in `database_schema.md`; and implementation tasks and release gates
belong in `production_ready.md`.

**Implement the documented product correctly first. Do not add
infrastructure or complexity that the V1 requirements do not need.**

------------------------------------------------------------------------

**End of Document --- TGM-SRS-001**
