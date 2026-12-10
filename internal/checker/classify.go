package checker

import (
	"groupmanager/internal/model"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type Characteristics uint64

const (
	HasLink Characteristics = 1 << iota
	HasHyper
	HasUsername
	HasHashtag
	HasEnglish
	HasPersian
	HasText
	HasGame
	HasService
	HasInline
	HasBot
	HasForward
	HasEmoji
	HasOneEmoji
	HasJustEmoji
	HasEdit
	HasEditMedia
	HasPhoto
	HasSticker
	HasAnimatedSticker
	HasGIF
	HasLocation
	HasContact
	HasDocument
	HasCommand
	HasSpoiler
	HasVideo
	HasVideoNote
	HasAudio
	HasVoice
	HasMedia
)

var characteristicsByCode = map[string]Characteristics{
	"LINK": HasLink, "HYPER": HasHyper, "USERNAME": HasUsername, "HASHTAG": HasHashtag,
	"ENGLISH": HasEnglish, "PERSIAN": HasPersian, "TEXT": HasText, "GAME": HasGame,
	"TGSERVICE": HasService, "INLINE": HasInline, "BOTADDER": HasBot, "FORWARD": HasForward,
	"EMOJI": HasEmoji, "ONEEMOJI": HasOneEmoji, "JUSTEMOJI": HasJustEmoji, "EDIT": HasEdit,
	"EDITMEDIA": HasEditMedia, "PHOTO": HasPhoto, "STICKER": HasSticker,
	"ANIMATEDSTICKER": HasAnimatedSticker, "GIF": HasGIF, "LOCATION": HasLocation,
	"CONTACT": HasContact, "DOCUMENT": HasDocument, "COMMAND": HasCommand, "SPOILER": HasSpoiler,
	"VIDEO": HasVideo, "VIDEONOTE": HasVideoNote, "AUDIO": HasAudio, "VOICE": HasVoice, "MEDIA": HasMedia,
}

// Classify inspects Telegram metadata and Unicode text locally. Entity offsets
// are checked as UTF-16 offsets; malformed optional entities are ignored safely.
func Classify(m model.Message) Characteristics {
	var c Characteristics
	if m.Photo {
		c |= HasPhoto
	}
	if m.Video {
		c |= HasVideo
	}
	if m.VideoNote {
		c |= HasVideoNote
	}
	if m.Audio {
		c |= HasAudio
	}
	if m.Voice {
		c |= HasVoice
	}
	if m.Document {
		c |= HasDocument
	}
	if m.Animation {
		c |= HasGIF
	}
	if m.AnimatedSticker {
		c |= HasAnimatedSticker
	} else if m.Sticker {
		c |= HasSticker
	}
	if m.Contact {
		c |= HasContact
	}
	if m.Location {
		c |= HasLocation
	}
	if m.Game {
		c |= HasGame
	}
	if m.Forward {
		c |= HasForward
	}
	if m.Service {
		c |= HasService
	}
	if m.Inline {
		c |= HasInline
	}
	if c&(HasPhoto|HasVideo|HasVideoNote|HasAudio|HasVoice|HasDocument|HasGIF|HasSticker|HasAnimatedSticker) != 0 {
		c |= HasMedia
	}
	if m.Edited {
		c |= HasEdit
		if c&HasMedia != 0 {
			c |= HasEditMedia
		}
	}
	for _, u := range m.NewMembers {
		if u.IsBot {
			c |= HasBot
			break
		}
	}
	c |= classifyText(m.Text, m.Entities) | classifyText(m.Caption, m.CaptionEntities)
	if m.Dice {
		c |= HasEmoji | HasJustEmoji | HasOneEmoji
	}
	return c
}

func classifyText(text string, entities []model.Entity) Characteristics {
	if text == "" {
		return 0
	}
	var c Characteristics
	units := 0
	seenNonSpace := false
	hasNonASCII := false
	var prevRune rune
	for i, r := range text {
		if r >= utf8.RuneSelf {
			hasNonASCII = true
			units += utf16.RuneLen(r)
			if r >= 0x0600 && unicode.In(r, unicode.Arabic) && unicode.IsLetter(r) {
				c |= HasPersian
			}
		} else {
			units++
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				c |= HasEnglish
			}
		}
		if !seenNonSpace && !unicode.IsSpace(r) {
			seenNonSpace = true
			c |= HasText
			if r == '/' {
				c |= HasCommand
			}
		}
		if r == '@' || r == '#' {
			if i == 0 || (!unicode.IsLetter(prevRune) && !unicode.IsNumber(prevRune) && prevRune != '_') {
				next, _ := utf8.DecodeRuneInString(text[i+1:])
				if unicode.IsLetter(next) || unicode.IsNumber(next) || next == '_' {
					if r == '@' {
						c |= HasUsername
					} else {
						c |= HasHashtag
					}
				}
			}
		}
		prevRune = r
	}
	customEmoji := 0
	for _, e := range entities {
		if e.Offset < 0 || e.Length <= 0 || e.Offset > units-e.Length {
			continue
		}
		switch e.Type {
		case "url":
			c |= HasLink
		case "text_link":
			c |= HasHyper
		case "mention":
			c |= HasUsername
		case "hashtag":
			c |= HasHashtag
		case "bot_command":
			c |= HasCommand
		case "spoiler":
			c |= HasSpoiler
		case "custom_emoji":
			customEmoji++
		}
	}
	// Telegram emits URL/mention/hashtag entities. A limited textual fallback also
	// catches manually constructed updates without inventing external URL checks.
	if c&HasLink == 0 && (containsASCIIFold(text, "https://") || containsASCIIFold(text, "http://") || containsASCIIFold(text, "www.") || containsASCIIFold(text, "t.me/")) {
		c |= HasLink
	}
	if customEmoji > 0 {
		c |= HasEmoji
	}
	if hasNonASCII {
		count, only := emojiSummary(text)
		if count > 0 {
			c |= HasEmoji
			if only {
				c |= HasJustEmoji
				if count == 1 {
					c |= HasOneEmoji
				}
			}
		}
	}
	return c
}

// Emoji classification covers Unicode pictographs, flags, keycaps, common
// symbols, modifiers and ZWJ sequences. Bare digits/punctuation are not emoji.
// These explicit scalar ranges are a conservative V1 detector, not an external
// identity/reputation classifier. Emoji-only ignores whitespace between clusters.
func emojiBase(r rune) bool {
	if r >= 0x1F000 && r <= 0x1FAFF {
		return true
	}
	if r >= 0x2600 && r <= 0x27BF {
		return true
	}
	if r >= 0x2300 && r <= 0x23FF {
		return r == 0x231A || r == 0x231B || r == 0x2328 || r == 0x23CF || r >= 0x23E9 && r <= 0x23F3 || r >= 0x23F8 && r <= 0x23FA
	}
	if r >= 0x2B00 && r <= 0x2BFF {
		return r == 0x2B05 || r == 0x2B06 || r == 0x2B07 || r == 0x2B1B || r == 0x2B1C || r == 0x2B50 || r == 0x2B55
	}
	return r == 0x00A9 || r == 0x00AE || r == 0x203C || r == 0x2049 || r == 0x2122 || r == 0x2139 || r >= 0x2194 && r <= 0x2199 || r == 0x21A9 || r == 0x21AA || r == 0x3030 || r == 0x303D || r == 0x3297 || r == 0x3299
}
func emojiSummary(text string) (count int, only bool) {
	only = true
	prevBase := false
	join := false
	regional := false
	for i, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		if r == 0xFE0F || r == 0xFE0E || r == 0x200D || r >= 0x1F3FB && r <= 0x1F3FF || r >= 0xE0020 && r <= 0xE007F {
			if !prevBase {
				only = false
			}
			if r == 0x200D {
				join = true
			}
			continue
		}
		if r == '#' || r == '*' || r >= '0' && r <= '9' {
			tail := text[i+utf8.RuneLen(r):]
			if strings.HasPrefix(tail, "\uFE0F\u20E3") || strings.HasPrefix(tail, "\u20E3") {
				count++
				prevBase = true
				regional = false
				continue
			}
			only = false
			prevBase = false
			continue
		}
		if r == 0x20E3 && prevBase {
			continue
		}
		if emojiBase(r) {
			if r >= 0x1F1E6 && r <= 0x1F1FF {
				if !regional {
					count++
				}
				regional = !regional
			} else {
				if !join {
					count++
				}
				regional = false
			}
			join = false
			prevBase = true
			continue
		}
		only = false
		prevBase = false
		join = false
		regional = false
	}
	return count, only
}

// ASCII URL syntax is case-insensitive without allocating a lowercased message.
func containsASCIIFold(s, needle string) bool {
	for i := 0; i+len(needle) <= len(s); i++ {
		matched := true
		for j := range len(needle) {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
