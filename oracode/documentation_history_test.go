package oracode

import "testing"

func TestParseDocumentationGitLog(t *testing.T) {
	raw := "abc123\x1f2026-12-26T10:00:00+03:00\x1fJames\x1fAdd SDK consent guard\nM\tsdk/src/consent.ts\nA\tdocs/consent.md\n\ndef456\x1f2026-12-25T10:00:00+03:00\x1fJames\x1fInitial SDK\nA\tsdk/src/index.ts\n"
	got := parseDocumentationGitLog(raw)
	if len(got) != 2 {
		t.Fatalf("expected 2 commits, got %d", len(got))
	}
	if got[0].Subject != "Add SDK consent guard" || len(got[0].Changes) != 2 {
		t.Fatalf("unexpected first commit: %#v", got[0])
	}
	if got[1].Hash != "def456" || len(got[1].Changes) != 1 {
		t.Fatalf("unexpected second commit: %#v", got[1])
	}
}
