package oracode

import "testing"

func TestParseDocumentationFrontmatter(t *testing.T) {
	raw := "---\nstatus: draft\nverification: unverified\nsource_file: \"sdk/src/index.ts\"\nsource_symbol: \"initialize\"\nsource_sha256: abc123\n---\n\n# Initialize\n"
	got := parseDocumentationFrontmatter(raw)
	if got["status"] != "draft" || got["verification"] != "unverified" {
		t.Fatalf("unexpected status metadata: %#v", got)
	}
	if got["source_file"] != "sdk/src/index.ts" || got["source_symbol"] != "initialize" || got["source_sha256"] != "abc123" {
		t.Fatalf("unexpected source binding: %#v", got)
	}
}

func TestParseDocumentationFrontmatterIgnoresOrdinaryMarkdown(t *testing.T) {
	got := parseDocumentationFrontmatter("# No frontmatter\nsource_file: sdk/index.ts\n")
	if len(got) != 0 {
		t.Fatalf("expected no metadata, got %#v", got)
	}
}
