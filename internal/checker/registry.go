package checker

import "strings"

// Definition is static software capability metadata, never administrator code.
type Definition struct {
	Code      string
	Name      string
	Supported bool
	Workflow  bool
	Reason    string
}

var definitions = []Definition{
	{Code: "LINK", Name: "Link", Supported: true},
	{Code: "HYPER", Name: "Hyper", Supported: true},
	{Code: "USERNAME", Name: "Username", Supported: true},
	{Code: "HASHTAG", Name: "Hashtag", Supported: true},
	{Code: "ENGLISH", Name: "English", Supported: true},
	{Code: "PERSIAN", Name: "Persian", Supported: true},
	{Code: "TEXT", Name: "Text", Supported: true},
	{Code: "BADWORD", Name: "Badword", Reason: "No approved bad-word vocabulary was supplied; use explicit word filters."},
	{Code: "GAME", Name: "Game", Supported: true},
	{Code: "TGSERVICE", Name: "TgService", Supported: true},
	{Code: "INLINE", Name: "Inline", Supported: true},
	{Code: "BOT", Name: "Bot", Supported: true, Workflow: true},
	{Code: "BOTADDER", Name: "BotAdder", Supported: true},
	{Code: "FORWARD", Name: "Forward", Supported: true},
	{Code: "EMOJI", Name: "Emoji", Supported: true},
	{Code: "ONEEMOJI", Name: "OneEmoji", Supported: true},
	{Code: "JUSTEMOJI", Name: "JustEmoji", Supported: true},
	{Code: "EDIT", Name: "Edit", Supported: true},
	{Code: "EDITMEDIA", Name: "EditMedia", Supported: true},
	{Code: "PHOTO", Name: "Photo", Supported: true},
	{Code: "STICKER", Name: "Sticker", Supported: true},
	{Code: "ANIMATEDSTICKER", Name: "AnimatedSticker", Supported: true},
	{Code: "GIF", Name: "Gif", Supported: true},
	{Code: "LOCATION", Name: "Location", Supported: true},
	{Code: "CONTACT", Name: "Contact", Supported: true},
	{Code: "DOCUMENT", Name: "Document", Supported: true},
	{Code: "PIN", Name: "Pin", Supported: true, Workflow: true},
	{Code: "COMMAND", Name: "Command", Supported: true},
	{Code: "SPOILER", Name: "Spoiler", Supported: true},
	{Code: "VIDEO", Name: "Video", Supported: true},
	{Code: "VIDEONOTE", Name: "VideoNote", Supported: true},
	{Code: "AUDIO", Name: "Audio", Supported: true},
	{Code: "VOICE", Name: "Voice", Supported: true},
	{Code: "CMD", Name: "Cmd", Supported: true, Workflow: true},
	{Code: "TABCHI", Name: "Tabchi", Reason: "No reliable detection rules or thresholds were supplied."},
	{Code: "ADVERTISER", Name: "Advertiser", Reason: "No reliable advertisement classification rules were supplied."},
	{Code: "BIO", Name: "Bio", Reason: "No reliable bio detector was supplied; synchronous profile lookups are forbidden."},
	{Code: "MEDIA", Name: "Media", Supported: true},
	{Code: "TMEDIA", Name: "TMedia", Supported: true, Workflow: true},
	{Code: "CHAR", Name: "Char", Supported: true},
	{Code: "GROUP", Name: "Group", Supported: true, Workflow: true},
	{Code: "FILTER", Name: "Filter", Supported: true},
	{Code: "FLOOD", Name: "Flood", Supported: true},
	{Code: "LIMIT", Name: "Limit", Supported: true},
}

var byCode = func() map[string]Definition {
	m := make(map[string]Definition, len(definitions))
	for _, d := range definitions {
		m[d.Code] = d
	}
	return m
}()

// Definitions returns a copy: callers cannot change the static registry.
func Definitions() []Definition { return append([]Definition(nil), definitions...) }
func Resolve(name string) (Definition, bool) {
	code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(name), " ", ""))
	// Strict's source calls VideoNote "Selfie Video"; no other distinct controls merge.
	if code == "SELFIEVIDEO" {
		code = "VIDEONOTE"
	}
	d, ok := byCode[code]
	return d, ok
}
