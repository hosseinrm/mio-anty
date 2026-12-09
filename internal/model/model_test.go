package model

import (
	"encoding/json"
	"testing"
)

func TestPolicyHashCanonicalAndScopeBound(t *testing.T) {
	p := Policy{Scope: Scope{BotID: 1, ChatID: -100}, Revision: 2, SchemaVersion: 1, Settings: map[string]json.RawMessage{"z": json.RawMessage(`{"x":1}`), "a": json.RawMessage(`true`)}}
	if err := p.Seal(); err != nil {
		t.Fatal(err)
	}
	original := p.ContentHash
	p.Settings = map[string]json.RawMessage{"a": json.RawMessage(`true`), "z": json.RawMessage(`{ "x": 1 }`)}
	if hash, _ := p.Hash(); hash != original {
		t.Fatal("map order or whitespace changed digest")
	}
	p.BotID = 2
	if hash, _ := p.Hash(); hash == original {
		t.Fatal("digest omitted tenant")
	}
}
func TestSharedTextNormalization(t *testing.T) {
	if NormalizeText("CAFE\u0301") != "café" {
		t.Fatal("NFC case fold")
	}
	if NormalizeText("Straße") != "strasse" {
		t.Fatal("Unicode fold")
	}
}
