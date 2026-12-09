# DIGI ANTI — commands and full explanations

Source: [@digi6bot](https://t.me/digi6bot), read in your Telegram account on **2026-12-06**. **English only**, as requested.

This file preserves the complete text of all **93 command-bearing help topics**, including definitions, examples, variables, permissions, reply/username/ID usage, limitations, and notes. It also includes `/start` and the `gpid` setup command found outside the guide. The bot's spelling and inconsistent command variants are retained; statements below are the bot's own documentation. Spoiler examples use `||text||` notation.

For inline (“glass”) buttons, menu navigation, setup flows, language choices, informational pages, and access limitations, see [detail.md](detail.md).

## Contents

- [Start the bot](#start-the-bot)
- [Private group-settings setup](#private-group-settings-setup)
- [Locks](#help-locks)
- [Tabchis (cli bot)](#help-tabchis-cli-bot)
- [Settings](#help-settings)
- [Punishing](#help-punishing)
- [User panel](#help-user-panel)
- [Promote & demoting](#help-promote-demoting)
- [Clearing](#help-clearing)
- [Filter words](#help-filter-words)
- [Greeting](#help-greeting)
- [ForceAdd](#help-forceadd)
- [statistics](#help-statistics)
- [ForceJoin](#help-forcejoin)
- [Auto-Answer](#help-auto-answer)
- [Fun & Utilize](#help-fun-utilize)

## Start the bot

**Command:**

- ▸`/start`

**Definition shown in Telegram’s command menu:** 🤖 Start the bot.

This opens the private bot’s main menu.

## Private group-settings setup

Currently, no groups are associated with you.  

**If you are a group creator:**  

1. Open the desired group in Telegram.  

2. Type the command `gpid` in the chat window.  

3. Copy the provided numerical ID.  

4. Send the copied ID to this chat.  

**The bot will verify the ID:**  
• If you are the creator, the group details will be displayed.  
• You can then customize the group settings as needed.  

Note: This process helps ensure only authorized individuals modify group settings.

<a id="help"></a>

## Help

📚 Main page guide:

<a id="help-locks"></a>

### Locks

🔒 Guide for lock management:

<a id="help-locks-link"></a>

#### Link

**LINK**  

- Stop all users from sending links  

Example Link:  
[https://t.me/link4you](https://t.me/link4you)  

**Commands:**  

- ▸`Lock Link `  

- ▸`Unlock Link `  

~ ~ ~ ~ ~ ~ ~ ~ ~ ~  
**HYPERLINk**  

- Stop all users from sending hyperlinks  

Example Hyperlink:  
[Lɪɴᴋ4Yᴏᴜ](https://t.me/link4you)  

**Commands:**  

- ▸`Lock Hyper `  

- ▸`Unlock Hyper`

<a id="help-locks-username"></a>

#### Username

**USERNAME**  

- Stop all users from sending usernames  

Example Username:  
[@link4you](https://t.me/link4you)  

**Commands:**  

- ▸`Lock Username `  

- ▸`Unlock Username`

<a id="help-locks-hashtag"></a>

#### Hashtag

**HASHTAG**  

- Stop all users from sending hashtags  

Example Hashtag:  
[#link4you](tg://search_hashtag?hashtag=link4you)  

**Commands:**  

- ▸`Lock Hashtag `  

- ▸`Unlock Hashtag`

<a id="help-locks-english"></a>

#### English

**ENGLISH**  

- Stop all users from sending English letters  

Example Word:  
English  

**Commands:**  

- ▸`Lock English `  

- ▸`Unlock English`

<a id="help-locks-persian"></a>

#### Persian

**PERSIAN**  

- Stop all users from sending Persian letters  

Example Word:  
فارسی  

**Commands:**  

- ▸`Lock Persian `  

- ▸`Unlock Persian`

<a id="help-locks-text"></a>

#### Text

**TEXT**  

- Stop all users from sending text  

Example Word:  
متن text كتابة  

**Commands:**  

- ▸`Lock Text `  

- ▸`Unlock Text`

<a id="help-locks-bad-word"></a>

#### Bad word

**BADWORD**  

- Stop all users from sending badwords  

Example:  
||Forget it 😐😑😁||  

**Commands:**  

- ▸`Lock badword `  

- ▸`Unlock badword`

<a id="help-locks-game"></a>

#### Game

**GAME**  

- Stop all users from sending games  

Example:  
[@gamee](https://t.me/gamee)  

**Commands:**  

- ▸`Lock Game `  

- ▸`Unlock Game`

<a id="help-locks-service"></a>

#### service

**TELEGRAM SERVICE**  

- All Telegram Service messages will be deleted  

**Commands:**  

- ▸`Lock TgService `  

- ▸`Unlock TgService`

<a id="help-locks-inline-button"></a>

#### Inline button

**INLINE**  

- Stop all users from sending inline buttons  

**Commands:**  

- ▸`Lock Inline `  

- ▸`Unlock Inline`

<a id="help-locks-bot-bot-adder"></a>

#### Bot (bot adder)

**BOT**  

- Stop all users from adding bots  

**Commands:**  

- ▸`Lock Bot `  

- ▸`Unlock Bot `  

~ ~ ~ ~ ~ ~ ~ ~ ~ ~  
**Bot Adder**  

- The bot restricts non-admin users if they add a bot to the group  

**Commands:**  

- ▸`Lock BotAdder `  

- ▸`Unlock BotAdder`

<a id="help-locks-forward"></a>

#### Forward

**FORWARD**  

- Stop all users from forwarding messages  

**Commands:**  

- ▸`Lock Forward `  

- ▸`Unlock Forward`

<a id="help-locks-emoji"></a>

#### Emoji

**EMOJI**  

- Stop all users from sending emoji  

> This lock has three different modes  

➊ Emoji Only Lock:  

- In this mode, only emojis sent either alone or in sequence without any text will be deleted. For example: 🎲 or 😐😍 or 😐😐😐😐  

➋ Single Emoji Lock:  

- In this mode, only emojis sent alone without any accompanying text, such as 😐 or 😂 or 😍, will be deleted. This includes animated emojis like 🎲 and 🎯 as well.  

➌ Full Emoji Lock:  

- In this mode, sending any form of emoji is prohibited, and posts containing emojis, whether with text or without, will be deleted.  

**Commands:**  

- ▸`Lock Emoji `  

- ▸`Lock OneEmoji `  

- ▸`Lock JustEmoji `  

- ▸`Unlock Emoji`

<a id="help-locks-edit"></a>

#### Edit

**EDIT**  

- Stop all users from editing messages  

**Commands:**  

- ▸`Lock Edit `  

- ▸`Unlock Edit `  

~ ~ ~ ~ ~ ~ ~ ~ ~ ~  
**EDIT MEDIA**  

- Stop all users from editing media messages  

Note:  

> Edit and telegram reaction messages interfere with each other to a negligible extent, so it is recommended to enable only one of them at a time.  

**Commands:**  

- ▸`Lock EditMedia `  

- ▸`Unlock EditMedia`

<a id="help-locks-photo"></a>

#### Photo

**PHOTO**  

- Stop all users from sending photos  

**Commands:**  

- ▸`Lock Photo `  

- ▸`Unlock Photo`

<a id="help-locks-sticker"></a>

#### Sticker

**STICKER**  

- Stop all users from sending stickers  

**Commands:**  

- ▸`Lock Sticker `  

- ▸`Lock AnimatedSticker `  

- ▸`Unlock Sticker `  

- ▸`Unlock AnimatedSticker`

<a id="help-locks-gif"></a>

#### Gif

**GIF**  

- Stop all users from sending GIFs  

**Commands:**  

- ▸`Lock Gif `  

- ▸`Unlock Gif`

<a id="help-locks-location"></a>

#### Location

**LOCATION**  

- Stop all users from sending locations  

**Commands:**  

- ▸`Lock Location `  

- ▸`Unlock Location`

<a id="help-locks-contact"></a>

#### Contact

**CONTACT**  

- Stop all users from sending contacts  

**Commands:**  

- ▸`Lock Contact `  

- ▸`Unlock Contact`

<a id="help-locks-file"></a>

#### File

**DOCUMENT**  

- Stop all users from sending documents ( pdf, apk, etc. )  

**Commands:**  

- ▸`Lock Document `  

- ▸`Unlock Document`

<a id="help-locks-pin"></a>

#### Pin

**PIN**  

- When a message is pinned from the linked channel, the bot will unpin it  

**Commands:**  

- ▸`Lock Pin `  

- ▸`Unlock Pin`

<a id="help-locks-cmd"></a>

#### Cmd

**COMMAND**  

- Stop all users from sending commands  

Example:  
`/start` , `/help`  

**Commands:**  

- ▸`Lock Command `  

- ▸`Unlock Command`

<a id="help-locks-spoiler"></a>

#### Spoiler

**SPOILER**  

- Stop all users from sending spoilers  

Example:  
||This is a spoiler||  

**Commands:**  

- ▸`Lock Spoiler `  

- ▸`Unlock Spoiler`

<a id="help-locks-video-video-note"></a>

#### Video (video note)

**VIDEO**  

- Stop all users from sending videos  

**Commands:**  

- ▸`Lock Video `  

- ▸`Lock VideoNote `  

- ▸`Unlock Video `  

- ▸`Unlock VideoNote`

<a id="help-locks-audio-voice"></a>

#### Audio (voice)

**AUDIO**  

- Stop all users from sending audio  

**Commands:**  

- ▸`Lock Audio `  

- ▸`Lock Voice `  

- ▸`Unlock Audio `  

- ▸`Unlock Voice`

<a id="help-locks-cmd-2"></a>

#### CMD

**GENERAL COMMAND**  

- This lock is enabled by default, meaning that regular users cannot execute entertainment commands in the group.  

> By disabling this lock, regular users can use entertainment commands such as fortune-telling, jokes, exchange rates, etc.  

**Commands:**  

- ▸`Lock Cmd `  

- ▸`Unlock Cmd`

<a id="help-tabchis-cli-bot"></a>

### Tabchis (cli bot)

**TABCHI**  

- Guide to Recognizing and Dealing with Tabchi  

> Tabchi refers to bots or fraudulent user accounts that join groups generally for advertising purposes. This guide will help you identify different types of Tabchis and deal with them.  

Types of Tabchi:  

➊ Advertiser  
This type of Tabchi sends links, files, and advertising messages. If you have a busy group and check the group's activities, you will see that a large number of ads have been sent and deleted by the bot. 99 percent of these ads are the work of Tabchi.  

➋ Bot Adder  
This type of Tabchi, after joining the group, adds other bots for advertising and recruitment.  

➌ Member Recruiter  
This type of Tabchi, with fake profiles, especially with girls' names and pictures, tries to direct users to private conversations and then to their advertising groups or channels.  
─┅━━━━┅─  

Methods of dealing:  

➊ Advertiser  
By activating the Tabchi lock, the entry and activity of Tabchis in your group will be severely limited.  

➋ Bot Adder  
For private groups, you can limit membership to invitation links to prevent the addition of the second type of Tabchis.  

➌ Member Recruiter  
There is no definitive and complete method for the third type of Tabchi; As you know, the Digi Anti bot, due to having many groups and an extremely powerful and unique Tabchi system, has been very successful in dealing with Tabchis. So there is not much to worry about in this regard. However, if your chat group is of the normal type, it is recommended to be less strict in applying the Tabchi lock. In any case, if necessary, you can also activate the advertiser lock and in the next step the identity verification lock.  

**Commands:**  

- ▸`Lock Tabchi `  

- ▸`Lock Advertiser `  

- ▸`Lock Bio `  

- ▸`Unlock Tabchi `  

- ▸`Unlock Advertiser `  

- ▸`Unlock Bio`

<a id="help-settings"></a>

### Settings

⚙️ Guide for settings:

<a id="help-settings-view-settings"></a>

#### View settings

**Settings**  

- With this feature, you can view and review all group settings.  

**Command:**  

- ▸`Settings`

<a id="help-settings-message-limit"></a>

#### Message limit

**Limit**  

- This feature is similar to the slow mode in telegram groups.  

- You can set the allowed number of user messages. If a user sends more messages than this limit, their subsequent messages will be deleted until the restriction is lifted.  

**Commands:**  

- ▸`Limit On `  

- ▸`Limit Off `  

- ▸`LimitCount 5 `  

- ▸`LimitTime 60`

<a id="help-settings-media-lock"></a>

#### Media lock

**Media**  

- With this feature, you can manage media restrictions in the group.  

- By locking media, users will not be able to send media in the group.  

**Commands:**  

- ▸`Lock Media `  

- ▸`UnLock Media `  

**Timed Media**  

- With this feature, you can lock media for a specified period of time.  

- For example, `Lock Media 2 d` means media is locked for 2 days. and after 2 days, media will be unlocked again.  

Variables: {minutes, hours, days, m, h, d}  

**Commands:**  

- ▸`Lock Media 2 d `  

- ▸`UnLock Media `  

**Temporary Media**  

- With this feature, you can set auto deletion time for sent media.  

- For example, `Lock TMedia 15` means sent media will be deleted after 15 minutes.  

**Commands:**  

- ▸`Lock TMedia 15 `  

- ▸`UnLock TMedia`

<a id="help-settings-strict"></a>

#### Strict

**Strict**  

- With this feature, you can specify punishments for sending various types of messages. For example, set the link lock in warning mode to warn the sender if a link is sent. You can enable or disable this feature with the following commands.  
    
**Commands:**  

- ▸`Strict On `  

- ▸`Strict Off `  

- Set the strict mode.  

> There are 4 modes available. For example, with the command `StrictMode Mute 40`, the bot's strict mode is set to mute, and the offender is muted for 40 minutes.  
>  
> **Commands:**  
>  ▸`StrictMode Mute `  
>  ▸`StrictMode Ban `  
>  ▸`StrictMode Warn `  
>  ▸`StrictMute 30 `  

- Set the strict types.  

> For example, sending the commands `Lock Strict Link`makes the bot monitor messages sent by users and punishes the user for sending a link.  
>  
> Configurable messages: {Link, Forward, Sticker, Animated Sticker, Voice, Audio, Photo, Selfie Video, GIF, English, Username}  
>  
> **Commands:**  
>  ▸`Lock Strict ` message type  
>  ▸`UnLock Strict ` message type

<a id="help-settings-add-admin"></a>

#### Add admin

**Add Admin**  

- With this feature, you can add a new admin to the group. Modify the permissions of admins added by the bot or remove them.  

**Commands:**  

- ▸`AddAdmin `  

- ▸`RemAdmin `  

- ▸`AdminList`

<a id="help-settings-antispam"></a>

#### AntiSpam

**Character**  

- With this feature, you can set the allowed number of characters in a message. If the number of characters in the sent message is more or less than the allowed number, the bot will delete the message.  

**Commands:**  

- ▸`SetMaxChar 150 `  

- ▸`SetMinChar 10 `  

- ▸`UnLock Char`

<a id="help-settings-auto-lock"></a>

#### Auto-lock

**Auto Lock**  

- With this feature, you can lock and unlock your group in 5 timed and daily modes.  

**Commands:**  

- ▸`SetAutoLock `  

- ▸`RemAutoLock `  

- ▸`AutoLockStatus`

<a id="help-settings-group-lock"></a>

#### Group lock

**Group Lock**  

- With this feature, you can permanently or temporarily lock your group.  

**Examples:**  

- `Lock Group 7 h`, the group will be locked for 7 hours.  

- `Lock Group`, the group will be locked permanently.  

- Optional Variables: {minutes, hours, days, m, h, d}  

**Commands:**  

- ▸`Lock Group `  

- ▸`Lock Group 7 h `  

- ▸`UnLock Group`

<a id="help-settings-antiflood"></a>

#### Antiflood

**Antiflood**  

- With this feature, you can set a limit on the number of consecutive messages a user can send.  

- For example, if you enable this feature and set the FloodCount to 10, any user who sends more than 10 messages in less than 3 seconds will be banned from the group.  

**Commands:**  

- ▸`Flood On `  

- ▸`Flood Off `  

- ▸`FloodMode Mute `  

- ▸`FloodMode Ban `  

- ▸`FloodMode Warn `  

- ▸`FloodMode TMute `  

- ▸`FloodCount 10`

<a id="help-punishing"></a>

### Punishing

⚖️ Guide for punishing users:

<a id="help-punishing-warning"></a>

#### Warning

**Warn**  

- A warning is a notification issued by the moderators to a user who has violated the group's rules or guidelines. It serves as a reminder and a chance to improve their behavior.  

Consequences of Warnings:  

> If a user accumulates a certain number of warnings exceeding the set limit, the bot will automatically enforce penalties based on the configured settings.  

These penalties might include:  
**Kicking:** Permanent removal from the group.  
**Restricting:** Limiting the user's ability to send messages.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`Warn `  

- ▸`RemWarn `  

- ▸`RemWarns `  

- ▸`SetWarn 5 `  

- ▸`SetWarnBan `  

- ▸`SetWarnMute `  

- ▸`WarnList `  

- ▸`Clean WarnList`

<a id="help-punishing-ban"></a>

#### Ban

**Ban**  

- The ban feature is designed to restrict disruptive users from participating in the group. It serves as a more severe measure compared to warnings and temporary restrictions.  

Explanation:  

- With the **Ban** command, the user is kicked from the group and added to the group's block list and the **Ban List** of the bot.  

- To unban a user, you must use the **Unban** command.  

- If a user is manually freed from the group's block list and enters the group, they will be banned again immediately due to being on the bot's Ban List.  

> With this feature, you can also ban a user who is not present in the group, so if they join later, they will be immediately expelled by the bot.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`Ban `  

- ▸`UnBan `  

- ▸`BanList `  

- ▸`Clean BanList`

<a id="help-punishing-mute"></a>

#### Mute

**Silence**  

- With this feature, you can mute a user in the group.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`Silent `  

- ▸`UnSilent `  

- ▸`SilentList `  

- ▸`Clean SilentList`

<a id="help-punishing-kick"></a>

#### Kick

**Kick**  

- With this feature, you can kick a user from the group.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`Kick `  

- ▸`UnKick`

<a id="help-punishing-temporary-mute"></a>

#### Temporary mute

**Mute**  

- With this feature, you can mute a user in a defined period of time.  

Example:  

- `Mute 5` the user will be muted for 5 Minutes.  

- `Mute 5 h` the user will be muted for 5 Hours.  

**Optional Variables:**  
Hour - h  
Day - d  
Week - w  

**Commands:**  

- ▸`Mute `  

- ▸`UnMute`

<a id="help-punishing-ban-2"></a>

#### Ban+

**Ban+**  

- With this feature, you can ban a user in a smooth way.  

- For example, by replying to a message and using the **Ban+** command, the user is banned, the replied message and the command sender's message are deleted. Also, the bot will not send any messages.  

- This command's function is specific to group owners and with a reply.  

**Command:**  

- ▸`Ban+`

<a id="help-user-panel"></a>

### User panel

**UPanel**  

- With this feature, you can manage regular or even promoted users in a advanced way.  

- The following commands can be performed with reply, username, mention, and numeric ID.  

**Command:**  

- ▸`UPanel`

<a id="help-promote-demoting"></a>

### Promote & demoting

👤 Guide for promoting and demoting users:

<a id="help-promote-demoting-owner-role"></a>

#### Owner role

**Owner**  

- The highest level of authority among the authorities in the group.  

- The owner can change all group settings without any restrictions and promote, demote, or restrict users (except for owners with the same rank).  

> Only the original creator of the group can promote or demote a user to the group owner.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`SetOwner `  

- ▸`RemOwner `  

- ▸`OwnerList `  

- ▸`Clean OwnerList`

<a id="help-promote-demoting-moderator-role"></a>

#### Moderator role

**MODERATOR**  

- The second level of authority among the authorities in the group.  

- The moderator can change most of the group settings and, if necessary, restrict and block non-admin users. The owner can customize the permissions of each moderator through the **UPanel**.  

> Moderators cannot promote or demote users.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`Promote `  

- ▸`Demote `  

- ▸`ModList `  

- ▸`Clean ModList `  

----------------  
**TEMP MODERATOR**  

- You can add a user to the moderator list for a specific period. After the time expires, the user's rank will be automatically removed.  

**How to use:**  
command \[number\] \[time unit\]  

**Allowed time units:**  
• `m` | `h` | `d` | `w`  

**Example:**  

> With the command `SetTempMod 10m`, you can add a user to the moderator list for 10 minutes.  

 

- The time unit is optional; if not provided, it defaults to minutes.  

- To remove the temporary VIP rank (before the time expires), use the regular **Remove VIP** command.  

**Command:**  

- ▸` SetTempMod`

<a id="help-promote-demoting-vip-role"></a>

#### Vip role

**VIP**  

- The third level of authority among the authorities in the group.  

- VIP users only have access to the bot's entertainment section and do not have access to the administrative and management sections.  

- The Bot locks have no effect on VIP users in normal mode, unless special restrictions are considered for them through the **UPanel**.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`SetVIP `  

- ▸`RemVIP `  

- ▸`VIPList `  

- ▸`Clean VIPList `  

----------------  
**TEMP VIP**  

- You can add a user to the VIP list for a specific period. After the time expires, the user's rank will be automatically removed.  

**How to use:**  
command \[number\] \[time unit\]  

**Allowed time units:**  
• `m` | `h` | `d` | `w`  

**Example:**  

> With the command `SetTempVIP 10h`, you can add a user to the VIP list for 10 hours.  

- The time unit is optional; if not provided, it defaults to minutes.  

**Command:**  

- ▸` SetTempVIP`

<a id="help-promote-demoting-exempted-role"></a>

#### Exempted role

**Exempt**  

- The Exempt users have no difference from regular users, and all locks affect them.  

- We can exempt users from Forced Add, Force Join, and Limit.  

The following commands can be performed with reply, username, mention, and numeric ID.  

**Commands:**  

- ▸`Exempt `  

- ▸`RemExempt `  

- ▸`ExemptList `  

- ▸`Clean ExemptList`

<a id="help-clearing"></a>

### Clearing

🗑 Guide for message clearing:

<a id="help-clearing-messages"></a>

#### Messages

**MESSAGE CLEAN**  

- With this feature, group administrators can delete a certain number of messages from the group.  

> Only messages from the last 48 hours will be deleted without distinction.  

> Group managers and owners can set up to five schedules for **automatic cleanup**  

**Commands:**  

- ▸`Del `count  

- ▸`SetAutoClean `  

- ▸`RemAutoClean `  

- ▸`AutoClean Stats`

<a id="help-clearing-warn-list"></a>

#### Warn list

**WARNS**  

- By this command, all users warns cleaned.  

**Command:**  

- ▸`Clean WarnList`

<a id="help-clearing-ban-list"></a>

#### Ban list

**BANS**  

- By this command, ban list cleaned and banned users can rejoin.  

**Command:**  

- ▸`Clean BanList`

<a id="help-clearing-mute-list"></a>

#### Mute list

**SILENCE**  

- By this command, silence list cleaned and silenced users can send messages again.  

**Command:**  

- ▸`Clean SilentList`

<a id="help-clearing-filter-list"></a>

#### Filter list

**FILTER**  

- By this command, all filtered words cleaned.  

**Command:**  

- ▸`Clean FilterList`

<a id="help-clearing-moderator-users"></a>

#### Moderator users

**MOD**  

- By this command, list of promoted users cleaned.  

- Only the bot's owner can use this command.  

**Command:**  

- ▸`Clean ModList`

<a id="help-clearing-exempted-users"></a>

#### Exempted users

**EXEMPT**  

- By this command, list of exempted users cleaned.  

**Command:**  

- ▸`Clean ExemptList`

<a id="help-clearing-vip-users"></a>

#### Vip users

**VIP**  

- By this command, list of VIP users cleaned.  

**Command:**  

- ▸`Clean VipList`

<a id="help-clearing-nickname-list"></a>

#### Nickname list

**NICKNAME**  

- By this command, all saved Nicknames from the bot's nickname list will be cleared.  

**Command:**  

- ▸`Clean Nicknames`

<a id="help-clearing-restricted"></a>

#### Restricted

**RESTRICT**  

- By this command, all restricted users unrestricted.  

**Command:**  

- ▸`Clean RestrictList`

<a id="help-clearing-blocked"></a>

#### Blocked

**BLOCKED**  

- By this command, list of group removed users are cleared.  

**Command:**  

- ▸`Clean BlockList`

<a id="help-clearing-fake-accounts"></a>

#### Fake accounts

**FAKE**  

- By this command, all fake accounts are removed from the group.  

**Command:**  

- ▸`Clean Fake`

<a id="help-clearing-bots"></a>

#### Bots

**BOTS**  

- By this command, all group bots, except for the admin bots, are removed.  

**Command:**  

- ▸`Clean Bots`

<a id="help-clearing-deleted"></a>

#### Deleted

**DELETED**  

- By this command, all user deleted accounts are removed from the group.  

**Command:**  

- ▸`Clean DeleteList`

<a id="help-filter-words"></a>

### Filter words

**FILTER**  

- Filters specific words in group. Automatically deletes messages containing those words and offers optional penalties for senders (warnings, bans, mutes).  

**Commands:**  

- ▸`AddFilter` {word} (deletes message only)  

- ▸`FilterWarn` {word} (deletes message and warns sender)  

- ▸`FilterBan` {word} (deletes message and bans sender)  

- ▸`FilterMute` {word} (deletes message and mutes sender)  

- ▸`RemFilter` {word} (removing words from the filter)  

- ▸`FilterList` (wiewing the filter list)  

- ▸`Clean FilterList` (clearing the filter list)  

**Filter Multiple Words:**  

- ▸`Filter `  

> With this command, which is much more efficient and simpler than the above method, after sending the "Filter" command and receiving the initial settings, all words sent by you will be continuously filtered.  

**Filter In Private:**  

- ▸`Panel PV `  

> If you don't want to filter words in the group, send the command "Panel PV" in the group. Enter the bot's private chat, then go to &gt; Lists &gt; Filter List. In this section, you can view, add, and clean the list of filtered words.

<a id="help-greeting"></a>

### Greeting

**WELCOME**  

- With this feature, The bot will send welcome message when a new user joins the group.  

**Variables:**  
• `!mention`: mentions new user's first name.  
• `!firstname`: Shows new user's first name.  
• `!lastname`: Shows new user's last name.  
• `!username`: Shows new user's username.  
• `!userid`: Shows new user's Telegram ID.  
• `!grouplink`: Shows the link to the group.  
• `!grouprules`: Shows your group's rules.  
• `!groupname`: Shows the name of your group.  
• `!date`: Shows date when the message is sent.  
• `!time`: Shows time when the message is sent.  
• `!emoji`: Adds a random friendly emoji.  

Example:  

- Imagine a new member named John joins your group called "Awesome Community." You've set the welcome message as:  

> Hi !mention, welcome to the !groupname group! We're thrilled to have you!  

- When John joins, the bot will automatically send:  

> Hi John , welcome to the Awesome Community group! We're thrilled to have you!  

**Welcome with Media:**  

- Take your welcome messages to the next level by adding pictures, videos, or other media as a visual accompaniment. The media will be sent along with your personalized welcome message as a caption or alone.  

**Commands:**  

- ▸`Welcome on `  

- ▸`Welcome off `  

- ▸`SetWelcome `  

- ▸`GetWelcome `  

- ▸`ReSetWelcome `  

- ▸`SetWelcomeTime 30 `  

- ▸`SetWelcomeMedia`

<a id="help-forceadd"></a>

### ForceAdd

**FORCE ADD**  

- With this feature, we can force members to add users to the group. All group members must add the specified number of users to be allowed to send messages.  

**Variables:**  
• `!needadd` : Shows the number of users required to add  
• `!remainadd` : Shows the (!needadd - !remainadd)  
• `!useradd` : Shows the number of user added.  

Note:  

> 1. We use the ForceAddStatus command to specify whether only new members or all group members are required to add members.  

> 2. We use the CleanForceAdd command to clear the history of mandatory adds, after that the group members will be required to add again.  

> 3. We use the SetForceAddText command to set a custom text for the force add message.  

> 4. We use the DelForceAddText command to delete a custom text for the force add message.  

> 5. We use the SetForceAddTime command to set auto delete time for the force add message.  

**Commands:**  

- ▸`ForceAdd on `  

- ▸`ForceAdd off `  

- ▸`SetForceAdd 3 `  

- ▸`ForceAddTime 30 `  

- ▸`ForceAddTime off `  

- ▸`SetForceAddText `  

- ▸`DelForceAddText `  

- ▸`ForceAddStatus All `  

- ▸`ForceAddStatus New `  

- ▸`CleanForceAdd`

<a id="help-statistics"></a>

### statistics

**STATISTICS**  

- With this feature, group admins can check the chat and add statistics of all users.  

**Note:**  

> We can use **SetAutoStats** to automatically send group statistics at specified times.  

> We can use **UserStats** by replying to a user's chat to check their statistics for the last 7 days.  

**Commands:**  

- ▸`Stats `  

- ▸`AddStats `  

- ▸`RankStats `  

- ▸`Stats 30 `  

- ▸`TotalStats `  

- ▸`WeeklyStats `  

- ▸`UserStats `replying to a message  

- ▸`SetAutoStats `  

- ▸`RemAutoStats `  

- ▸`StatsStatus`

<a id="help-forcejoin"></a>

### ForceJoin

**FORCE JOIN**  

- With this feature, we can force members to join the specified channel or group to be allowed to send messages.  

**Note:**  

> 1. To use this feature, the bot must be admin in the destination.  

> 2. Both private and public channels or groups are configurable.  

> 3. We use the SetForceJoinText command to set a custom message for force join messages.  

**Commands:**  

- ▸`ForceJoin on `  

- ▸`ForceJoin off `  

- ▸`SetForceJoinText `  

- ▸`DelForceJoinText `  

- ▸`ForceJoinStatus`

<a id="help-auto-answer"></a>

### Auto-Answer

◄ Auto-Answer  

With this powerful feature, you can teach the bot to respond with custom messages or media (text, photo, video, audio, voice, GIF, sticker, file, etc.) whenever specific words or phrases are sent in the group.  

❚ **Steps to set up:**  
➊ Send `SetAnswer` in the group and tap to enter private chat.  
➋ Select target audience (All Users, Promoted Only, or Owners Only).  
➌ Send the trigger word or phrase (e.g. `price`, `rules`, `admin`, etc.).  
➍ Send the response message or media.  

❚ **Features:**  
• **Random Responses:** Add up to 20 different responses for a single trigger word.  
• **All Media Supported:** Photos, videos, voice notes, songs, files, GIFs, stickers, and video notes.  
• **Anti-Spam:** Smart cooldown preventing message flooding.  

❯❯ Commands:  

- ❯` SetAnswer `  

- ❯` AnswerList `  

- ❯` Clean AnswerList`

<a id="help-fun-utilize"></a>

### Fun & Utilize

🎮 Guide for fun features:

<a id="help-fun-utilize-font"></a>

#### Font

**FONT**  

- By using this command, you can convert a word into various beautiful fonts.  

**Command:**  

- ▸`font ` text

<a id="help-fun-utilize-news"></a>

#### News

**NEWS**  

- By using this command, you can receive the latest news.  

**Command:**  

- ▸`news`

<a id="help-fun-utilize-echo"></a>

#### Echo

**ECHO**  

- Turn your bot into a message clone machine!  

> With this amazing feature, you can make your bot repeat any message as if it was speaking its own words.  

**How to use it:**  

1. Reply to the message you want the bot to send.  

2. Type echo followed by a space and your desired text.  

3. The bot will delete your message and send your text as its own.  

Example:  
Let's say you want the bot to send your friend Mary a message saying "Hi Mary! How are you?"  

1. Reply to Mary's message.  

2. Type echo Hi Mary! How are you? and send it.  

3. The bot will delete your message and send Hi Mary! How are you? to Mary as if it came from the bot itself.  

**Command:**  

- ▸`echo`

<a id="help-fun-utilize-time"></a>

#### Time

**TIME**  

- By using this command, you can get the current time and date.  

**Command:**  

- ▸`time`

<a id="help-fun-utilize-calendar"></a>

#### Calendar

**CALENDAR**  

- By using this command, you can receive the calendar and events of the current month.  

**Command:**  

- ▸`date`

<a id="help-fun-utilize-bio"></a>

#### Bio

**Bio**  

- By using this command, you can randomly receive short and beautiful texts suitable for Telegram, Instagram, or Twitter bio.  

**Command:**  

- ▸`bio `  

- ▸`bio ` word

<a id="help-fun-utilize-fortune"></a>

#### Fortune

**Fortune**  

- By using this command, you can receive your fortune-telling.  

**Command:**  

- ▸`fortune telling`

<a id="help-fun-utilize-create-sticker-pack"></a>

#### Create sticker pack

You can easily create and manage your stickers with these features:  

**AddSticker**  
• Reply to a photo or sticker and type the command. On your first use, the bot will create a new pack and add your sticker to it. For future uses, the sticker will be added to the same pack.  

**DelSticker**  
• Reply to a sticker from your packs and type the command to remove it.  

**CreatePack**  
• Reply to any sticker and type the command. The bot will create a new pack and add your sticker to it. From then on, new stickers will be added to this pack.  

**DelPack**  
• Reply to a sticker from your pack and type the command to delete the entire pack.  

**PacksList**  
• Use this command to get a list of all the sticker packs you've created and manage them.  

**ToPhoto**  
• Reply to any sticker and send the Sticker to Photo command to convert it to a photo.  

**ToSticker**  
• Reply to a video or GIF and send the command to turn it into several animated stickers. Note that stickers created this way are not automatically added to a pack.  

**ToGIF**  
• Reply to an animated sticker and type the Sticker to GIF command to convert it to a GIF file.  

**Command:**  

- ▸`AddSticker `  

- ▸`DelSticker `  

- ▸`CreatePack `  

- ▸`DelPack `  

- ▸`PackList `  

- ▸`ToPhoto `  

- ▸`ToSticker `  

- ▸`ToGIF`

<a id="help-fun-utilize-poem"></a>

#### Poem

**Poem**  

- By using this command, you can randomly receive a piece of poetry.  

Example:  
To receive specific poems, after the `poem` command, write your desired word with a space. You will receive poems containing that word.  

**Command:**  

- ▸`poem`

<a id="help-fun-utilize-joke"></a>

#### Joke

**Joke**  

- By using this command, you can randomly receive a joke.  

**Command:**  

- ▸`joke`

<a id="help-fun-utilize-azan"></a>

#### Azan

**Prayer Times**  

- By using this command, you can get the Islamic prayer times for your city.  

Example:  
With the command ( `azan tehran` ), the bot will send you the prayer times for Tehran.  

**Command:**  

- ▸`azan ` city name

<a id="help-fun-utilize-currency"></a>

#### Currency

**Currency**  

- By using this command, you can get the exchange rates for currency, gold, and other digital currencies.  

**Command:**  

- ▸`currency`

<a id="help-fun-utilize-id"></a>

#### ID

**Profile**  

- By using this command, you can get information about your or another user's Telegram profile.  

> This command can be used, using the username, replying to a message, or the numerical ID.  

Example:  
`id @username`  
`id 123456789`  
`id` a replied message.  

**Command:**  

- ▸`id`

<a id="help-fun-utilize-translate"></a>

#### Translate

**Translate**  

- Using this feature and replying to the desired message, you can translate the text of the message into your preferred language.  

Example:  

> With the command ( `tr fa` ), the bot will translate the text of the replied message into Persian.  

> with the command ( `tr en` ), the bot will translate the text of the replied message into English.  

fa = Persian  
en = English  
ar = Arabic  
ru = Russian  
es = Spanish  
tr = Turkish  
az = Azerbaijani  
ku = Kurdish  
hy = Armenian  

**Command:**  

- ▸`tr`

<a id="help-fun-utilize-information"></a>

#### Information

**Info**  

- Using this feature you can get information about your or another user.  

**Command:**  

- ▸`info`

<a id="help-fun-utilize-join-date"></a>

#### Join date

**Join Date**  

- Using this feature and replying to the desired message, you can get the join date of the user or other users.  

**Command:**  

- ▸`JoinDate`

<a id="help-fun-utilize-nickname"></a>

#### Nickname

**Nickname**  

- Nickname is a feature that you can set a nikname of your user or other users in the bot.  

> This nikname used when you call the bot.  

**Example:**  

- With the command `setNickname captain` you can set Nickname to "captain". And each time you call the bot, it will call you as "hello captain", "yes captain" and so on.  

**Commands:**  

- ▸`Nickname ` add reply to get the Nickname  

- ▸`SetNickname {Nickname}` add reply to set Nickname  

- ▸`DelNickname `  

- ▸`NicknameList `  

- ▸`Clean Nicknames`

<a id="help-fun-utilize-tag"></a>

#### Tag

- With this command, you can tag users in the group.  

**Command:**  

- ▸`Tag`

<a id="help-fun-utilize-asl"></a>

#### ASL

- With this feature, you can save the your or another user Asl (Sex/Age/Location) information in the bot.  

Note:  

> You can also save your Asl in all groups with the command `SetGlobalAsl`.  

**Commands:**  

- ▸`Asl `get asl  

- ▸`MyAsl `get my asl  

- ▸`SetAsl `set asl  

- ▸`DelAsl `  

- ▸`SetGlobalAsl`

<a id="help-fun-utilize-rules"></a>

#### Rules

- With this feature, you can get/set/delete the group rules in the bot.  

**Commands:**  

- ▸`Rules `  

- ▸`SetRules `  

- ▸`DelRules`

<a id="help-fun-utilize-meaning"></a>

#### Meaning

**Meaning**  

- With this command, you can get the meanings of words.  

Example:  

> With the command `getmeans hello`, you can get the meaning of "hello".  

**Command:**  

- ▸`getmeans`

<a id="help-fun-utilize-profile"></a>

#### Profile

**Profile Picture**  

- With this command, you can get the profile picture of your user and other users.  

Example:  

> With the command `getpro 3`, you can get the third profile picture.  

**Commands:**  

- ▸`getpro`

<a id="help-fun-utilize-group-link"></a>

#### Group link

▪️With this feature, you can get/set/delete the group link in the bot.  

**Commands:**  

- ▸`Link `  

- ▸`SetLink `  

- ▸`DelLink `  

- ▸`CreateLink`

<a id="help-fun-utilize-pin"></a>

#### Pin

**Pin**  

- With this command and by replying to a message, you can pin and unpin messages.  

**Commands:**  

- ▸`Pin `  

- ▸`Unpin `  

Note:  

> You can pin a message with auto unpin mode  

Example:  

> With the command `Pin 5`, the message will be pinned and automatically unpinned after 5 minutes.

<a id="help-fun-utilize-weather"></a>

#### Weather

**Weather**  

- With this command, you can get the weather conditions for the specified city.  

Example:  

> With the command `weather Tehran`, you can get the weather conditions for Tehran.  

**Command:**  

- ▸`Weather`

<a id="help-fun-utilize-set-photo"></a>

#### Set photo

**SetPhoto**  

- With this command, you can change the group profile picture.  

Example:  

> Reply to the desired image and send the command `setphoto`.  

**Command:**  

- ▸`SetPhoto`
