package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"groupmanager/internal/model"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxGlobalFilterImportBytes = 64 * 1024 * 1024
	maxGlobalFilterWordRunes   = 256
)

type globalFilterCLIStore interface {
	AddGlobalFilters(ctx context.Context, normWords ...string) (int64, error)
	RemoveGlobalFilters(ctx context.Context, normWords ...string) (int64, error)
	ListGlobalFilters(ctx context.Context) ([]string, error)
}

func normalizeCLIWords(rawWords []string) ([]string, int) {
	seen := make(map[string]struct{}, len(rawWords))
	out := make([]string, 0, len(rawWords))
	skipped := 0
	for _, raw := range rawWords {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxGlobalFilterWordRunes {
			skipped++
			continue
		}
		norm := model.NormalizeText(trimmed)
		if norm == "" {
			skipped++
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out, skipped
}

// parseImportWords reads newline-delimited words from r, strips UTF-8 BOM,
// '#' comments and blank lines, normalizes each entry via model.NormalizeText,
// and deduplicates while preserving deterministic order.
func parseImportWords(r io.Reader) ([]string, int, error) {
	if r == nil {
		return nil, 0, errors.New("import reader unavailable")
	}
	limited := &io.LimitedReader{R: r, N: maxGlobalFilterImportBytes + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 0, 4096), 256*1024)

	seen := make(map[string]struct{})
	out := make([]string, 0, 64)
	skipped := 0
	firstLine := true
	for scanner.Scan() {
		line := scanner.Text()
		if firstLine {
			line = strings.TrimPrefix(line, "\ufeff")
			firstLine = false
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxGlobalFilterWordRunes {
			skipped++
			continue
		}
		norm := model.NormalizeText(trimmed)
		if norm == "" {
			skipped++
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	if err := scanner.Err(); err != nil {
		return nil, skipped, errors.New("import stream read failed")
	}
	if limited.N == 0 {
		return nil, skipped, errors.New("import stream exceeds maximum allowed size")
	}
	return out, skipped, nil
}

func runGlobalFilterCLI(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, store globalFilterCLIStore) error {
	if store == nil {
		return errors.New("global filter store unavailable")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if len(args) == 0 {
		return errors.New("usage: tgm global-filter <add|remove|import|list>")
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]
	switch sub {
	case "add":
		if len(rest) == 0 {
			return errors.New("usage: tgm global-filter add <word1> [word2 ...]")
		}
		words, skipped := normalizeCLIWords(rest)
		if len(words) == 0 {
			return errors.New("no valid filter words provided")
		}
		added, err := store.AddGlobalFilters(ctx, words...)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "added=%d submitted=%d skipped=%d\n", added, len(words), skipped)
		return err
	case "remove":
		if len(rest) == 0 {
			return errors.New("usage: tgm global-filter remove <word1> [word2 ...]")
		}
		words, skipped := normalizeCLIWords(rest)
		if len(words) == 0 {
			return errors.New("no valid filter words provided")
		}
		removed, err := store.RemoveGlobalFilters(ctx, words...)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "removed=%d submitted=%d skipped=%d\n", removed, len(words), skipped)
		return err
	case "import":
		fs := flag.NewFlagSet("import", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		filePath := fs.String("file", "", "path to newline-delimited filter word file")
		if err := fs.Parse(rest); err != nil {
			return errors.New("usage: tgm global-filter import [--file <path>]")
		}
		if fs.NArg() != 0 {
			return errors.New("usage: tgm global-filter import [--file <path>]")
		}
		reader := stdin
		if *filePath != "" {
			f, err := os.Open(*filePath)
			if err != nil {
				return errors.New("cannot open import file")
			}
			defer f.Close()
			reader = f
		}
		words, skipped, err := parseImportWords(reader)
		if err != nil {
			return err
		}
		var added int64
		if len(words) > 0 {
			added, err = store.AddGlobalFilters(ctx, words...)
			if err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(stdout, "imported=%d unique=%d skipped=%d\n", added, len(words), skipped)
		return err
	case "list":
		if len(rest) != 0 {
			return errors.New("usage: tgm global-filter list")
		}
		words, err := store.ListGlobalFilters(ctx)
		if err != nil {
			return err
		}
		sorted := slices.Clone(words)
		slices.Sort(sorted)
		bw := bufio.NewWriter(stdout)
		for _, w := range sorted {
			if _, err := bw.WriteString(w); err != nil {
				return err
			}
			if err := bw.WriteByte('\n'); err != nil {
				return err
			}
		}
		return bw.Flush()
	default:
		return errors.New("usage: tgm global-filter <add|remove|import|list>")
	}
}
