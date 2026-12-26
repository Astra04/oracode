package oracode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newPreparedContextServer(t *testing.T, files map[string]string) *MCPServer {
	t.Helper()
	root := t.TempDir()
	for name, source := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := NewIndex(DefaultSecurityPolicy(root))
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		lang, ok := DetectOraLanguage(name)
		if !ok {
			continue // Documentation fixtures are read by PrepareEditContext, not the code index.
		}
		if err := idx.IndexFile(name, lang); err != nil {
			t.Fatalf("index %s: %v", name, err)
		}
	}
	return NewMCPServer(idx)
}

func TestPrepareEditContextRequiresExactDefinition(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\n\nimport \"strings\"\n\nfunc NormalizeName(value string) string {\n return strings.TrimSpace(value)\n}\n",
	})
	defer server.Close()

	ctx, err := server.PrepareEditContext("service.go", "NormalizeName", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !ctx.ReadyToEdit {
		t.Fatalf("expected complete context to be ready: warnings=%v", ctx.Warnings)
	}
	if ctx.DefinitionCandidates != 1 || ctx.DefinitionLine == 0 {
		t.Fatalf("expected one located definition, got %+v", ctx)
	}
	if ctx.FileSHA256 == "" || ctx.Signature == "" || ctx.Body == "" {
		t.Fatalf("expected hash, signature and body, got %+v", ctx)
	}
	if len(ctx.Imports) == 0 || !strings.Contains(strings.Join(ctx.Imports, " "), "strings") {
		t.Fatalf("expected imports in context, got %v", ctx.Imports)
	}
}

func TestPrepareEditContextRejectsWrongFile(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\nfunc NormalizeName(value string) string { return value }\n",
		"other.go":   "package sample\nfunc Other() {}\n",
	})
	defer server.Close()

	if _, err := server.PrepareEditContext("other.go", "NormalizeName", "", 2); err == nil {
		t.Fatal("expected symbol/file mismatch to be rejected")
	}
}

func TestPrepareEditContextMarksActiveIndexAsNotReady(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\nfunc NormalizeName(value string) string { return value }\n",
	})
	defer server.Close()
	server.idx.IndexingActive.Store(true)

	ctx, err := server.PrepareEditContext("service.go", "NormalizeName", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.ReadyToEdit || ctx.IndexFresh {
		t.Fatalf("active index must block edit readiness: %+v", ctx)
	}
	if !strings.Contains(strings.Join(ctx.Warnings, " "), "indexing is active") {
		t.Fatalf("expected stale-index warning, got %v", ctx.Warnings)
	}
}

func TestPrepareEditContextRejectsAmbiguousDefinitionsInFile(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\ntype A struct{}\ntype B struct{}\nfunc (A) Process() {}\nfunc (B) Process() {}\n",
	})
	defer server.Close()

	if _, err := server.PrepareEditContext("service.go", "Process", "", 2); err == nil {
		t.Fatal("expected same-named methods in one file to be rejected as ambiguous")
	}
}

func TestPrepareEditContextRetrievesRelatedDocumentation(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\nfunc NormalizeName(value string) string { return value }\n",
		"docs/naming.md": "# Naming contract\nNormalizeName trims user-provided names before persistence.\n",
		"docs/unrelated.md": "# Payments\nThis describes invoice reconciliation.\n",
	})
	defer server.Close()
	ctx, err := server.PrepareEditContext("service.go", "NormalizeName", "", 2)
	if err != nil { t.Fatal(err) }
	if (ctx.Documentation.Status != "found_unverified" && ctx.Documentation.Status != "possibly_stale") || len(ctx.Documentation.Matches) == 0 {
		t.Fatalf("expected relevant documentation, got %+v", ctx.Documentation)
	}
	if ctx.Documentation.Matches[0].File != "docs/naming.md" {
		t.Fatalf("expected naming docs to rank first, got %+v", ctx.Documentation.Matches[0])
	}
}

func TestPrepareEditContextReportsMissingDocumentation(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\nfunc NormalizeName(value string) string { return value }\n",
	})
	defer server.Close()
	ctx, err := server.PrepareEditContext("service.go", "NormalizeName", "", 2)
	if err != nil { t.Fatal(err) }
	if ctx.Documentation.Status != "missing" {
		t.Fatalf("expected missing documentation status, got %+v", ctx.Documentation)
	}
}

func TestWriteDocumentationDraftBindsDraftToPreparedSourceHash(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\nfunc NormalizeName(value string) string { return value }\n",
	})
	defer server.Close()
	ctx, err := server.PrepareEditContext("service.go", "NormalizeName", "", 2)
	if err != nil { t.Fatal(err) }
	path, docHash, err := server.WriteDocumentationDraft("service.go", "NormalizeName", ctx.FileSHA256, "## Purpose\nNormalizes a name before persistence.\n", "")
	if err != nil { t.Fatal(err) }
	if !strings.HasPrefix(path, ".oracode/docs/symbols/") || docHash == "" { t.Fatalf("unexpected documentation result: %s %s", path, docHash) }
	abs, err := server.idx.Policy.ResolveWorkspacePath(path)
	if err != nil { t.Fatal(err) }
	data, err := os.ReadFile(abs)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(data), "verification: unverified") || !strings.Contains(string(data), ctx.FileSHA256) {
		t.Fatalf("draft must retain source provenance and unverified status: %s", data)
	}
	if _, _, err := server.WriteDocumentationDraft("service.go", "NormalizeName", ctx.FileSHA256, "## Updated\n", "wrong-hash"); err == nil {
		t.Fatal("expected stale documentation hash to prevent overwrite")
	}
	if _, _, err := server.WriteDocumentationDraft("service.go", "NormalizeName", ctx.FileSHA256, "## Updated\n", docHash); err != nil {
		t.Fatalf("expected matching documentation hash to allow update: %v", err)
	}
}

func TestWriteDocumentationDraftRejectsChangedSource(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"service.go": "package sample\nfunc NormalizeName(value string) string { return value }\n",
	})
	defer server.Close()
	ctx, err := server.PrepareEditContext("service.go", "NormalizeName", "", 2)
	if err != nil { t.Fatal(err) }
	abs, err := server.idx.Policy.ResolveWorkspacePath("service.go")
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(abs, []byte("package sample\nfunc NormalizeName(value string) string { return value + \"!\" }\n"), 0o600); err != nil { t.Fatal(err) }
	if _, _, err := server.WriteDocumentationDraft("service.go", "NormalizeName", ctx.FileSHA256, "## Purpose\nDraft.\n", ""); err == nil {
		t.Fatal("expected changed source to reject documentation generated from stale context")
	}
}
