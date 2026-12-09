package model

import (
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"strings"
)

// NormalizeText is the single policy/filter/AutoAnswer NFC+case-folding contract.
// It does not equate Arabic/Persian letters or use compatibility normalization.
var fold = cases.Fold() // Fold is explicitly stateless and concurrency-safe.

func NormalizeText(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			if norm.NFC.IsNormalString(s) {
				return fold.String(s)
			}
			return fold.String(norm.NFC.String(s))
		}
	}
	return strings.ToLower(s)
}

func KnownPermission(code string) bool {
	switch code {
	case "MANAGE_GROUP", "MANAGE_LOCKS", "MANAGE_FILTERS", "MANAGE_WARNINGS", "MANAGE_BANS", "MANAGE_ROLES", "MANAGE_ENGAGEMENT", "EXECUTE_ADMIN_COMMANDS", "MANAGE_MUTES", "MANAGE_CLEANUP", "VIEW_STATS", "MANAGE_PERMISSIONS", "USE_ENTERTAINMENT":
		return true
	}
	return false
}
