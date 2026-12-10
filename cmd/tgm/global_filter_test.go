package main

import (
	"bytes"
	"context"
	"groupmanager/internal/model"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeCLIGlobalFilterStore struct {
	words map[string]struct{}
}

func newFakeCLIGlobalFilterStore() *fakeCLIGlobalFilterStore {
	return &fakeCLIGlobalFilterStore{words: map[string]struct{}{}}
}

func (f *fakeCLIGlobalFilterStore) AddGlobalFilters(_ context.Context, normWords ...string) (int64, error) {
	var added int64
	for _, w := range normWords {
		n := model.NormalizeText(strings.TrimSpace(w))
		if n == "" {
			continue
		}
		if _, ok := f.words[n]; !ok {
			f.words[n] = struct{}{}
			added++
		}
	}
	return added, nil
}

func (f *fakeCLIGlobalFilterStore) RemoveGlobalFilters(_ context.Context, normWords ...string) (int64, error) {
	var removed int64
	for _, w := range normWords {
		n := model.NormalizeText(strings.TrimSpace(w))
		if _, ok := f.words[n]; ok {
			delete(f.words, n)
			removed++
		}
	}
	return removed, nil
}

func (f *fakeCLIGlobalFilterStore) ListGlobalFilters(_ context.Context) ([]string, error) {
	out := make([]string, 0, len(f.words))
	for w := range f.words {
		out = append(out, w)
	}
	slices.Sort(out)
	return out, nil
}

func TestParseImportWordsCommentsAndPersianArabicNormalization(t *testing.T) {
	// Include UTF-8 BOM, '#' comments, blank lines, NFD decomposed Latin/Arabic-Persian,
	// Persian ZWNJ, Arabic kaf/yeh vs Persian kaf/yeh, duplicates, and an oversized entry.
	input := strings.Join([]string{
		"\ufeff# Header comment",
		"   # Indented comment",
		"",
		"   \t  ",
		"  CAFÉ  ",
		"cafe\u0301",               // NFD duplicate of CAFÉ -> must deduplicate
		"ا\u0653زمایش",             // NFD alef + maddah above -> NFC آزمایش
		"آزمایش",                   // Precomposed duplicate of above -> must deduplicate
		"می\u200cخواهم",            // Persian with ZWNJ
		"كلمة",                     // Arabic kaf
		"کلمه",                     // Persian kaf (distinct under model.NormalizeText)
		"يوسف",                     // Arabic yeh
		"یوسف",                     // Persian yeh (distinct under model.NormalizeText)
		strings.Repeat("ب", 257),   // Oversized (>256 runes) -> skipped
		string([]byte{0xff, 0xfe}), // Invalid UTF-8 -> skipped
	}, "\n")

	words, skipped, err := parseImportWords(strings.NewReader(input))
	if err != nil {
		t.Fatalf("parseImportWords failed: %v", err)
	}
	if skipped != 2 {
		t.Fatalf("skipped = %d, want 2", skipped)
	}

	want := []string{
		model.NormalizeText("CAFÉ"),
		model.NormalizeText("آزمایش"),
		model.NormalizeText("می\u200cخواهم"),
		model.NormalizeText("كلمة"),
		model.NormalizeText("کلمه"),
		model.NormalizeText("يوسف"),
		model.NormalizeText("یوسف"),
	}
	if !slices.Equal(words, want) {
		t.Fatalf("parsed words = %#v, want %#v", words, want)
	}
}

func TestRunGlobalFilterCLI(t *testing.T) {
	ctx := context.Background()
	store := newFakeCLIGlobalFilterStore()

	// 1. import from stdin
	var out bytes.Buffer
	stdin := strings.NewReader("# seed\n\n  Beta  \nAlpha\nalpha\n")
	if err := runGlobalFilterCLI(ctx, []string{"import"}, stdin, &out, store); err != nil {
		t.Fatalf("import stdin failed: %v", err)
	}
	if !strings.Contains(out.String(), "imported=2 unique=2 skipped=0") {
		t.Fatalf("unexpected stdin import summary: %q", out.String())
	}

	// 2. import from --file
	filePath := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(filePath, []byte("# comment\nGamma\nآزمایش\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runGlobalFilterCLI(ctx, []string{"import", "--file", filePath}, strings.NewReader(""), &out, store); err != nil {
		t.Fatalf("import --file failed: %v", err)
	}
	if !strings.Contains(out.String(), "imported=2 unique=2 skipped=0") {
		t.Fatalf("unexpected file import summary: %q", out.String())
	}

	// 3. add and remove
	out.Reset()
	if err := runGlobalFilterCLI(ctx, []string{"add", "Delta", "delta"}, nil, &out, store); err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if !strings.Contains(out.String(), "added=1 submitted=1") {
		t.Fatalf("unexpected add summary: %q", out.String())
	}

	out.Reset()
	if err := runGlobalFilterCLI(ctx, []string{"remove", "BETA"}, nil, &out, store); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if !strings.Contains(out.String(), "removed=1 submitted=1") {
		t.Fatalf("unexpected remove summary: %q", out.String())
	}

	// 4. list outputs sorted normalized words one per line to stdout.
	out.Reset()
	if err := runGlobalFilterCLI(ctx, []string{"list"}, nil, &out, store); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	wantList := strings.Join([]string{
		"alpha",
		"delta",
		"gamma",
		model.NormalizeText("آزمایش"),
	}, "\n") + "\n"
	if out.String() != wantList {
		t.Fatalf("list output = %q, want %q", out.String(), wantList)
	}

	// 5. invalid invocations fail cleanly.
	for _, badArgs := range [][]string{{}, {"unknown"}, {"add"}, {"remove"}, {"list", "extra"}, {"import", "extra"}} {
		if err := runGlobalFilterCLI(ctx, badArgs, strings.NewReader(""), &out, store); err == nil {
			t.Fatalf("expected error for args %v", badArgs)
		}
	}
}
