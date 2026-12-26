package oracode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentationProjectScopeFingerprintsSource(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"sdk/index.ts": "export function initialize() { return true; }\n",
		"sdk/client.ts": "export function send() { return true; }\n",
	})
	defer server.Close()
	scope, err := server.DocumentationProjectScope("sdk", 10)
	if err != nil {
		t.Fatal(err)
	}
	if scope.SourceCount != 2 || len(scope.SourceFiles) != 2 || len(scope.ScopeSHA256) != 64 {
		t.Fatalf("unexpected scope inventory: %+v", scope)
	}
	if scope.GitAvailable {
		t.Log("temporary fixture is not a Git repository; history is correctly marked unavailable")
	}
}

func TestWriteProjectDocumentationBindsToSourceFingerprint(t *testing.T) {
	server := newPreparedContextServer(t, map[string]string{
		"sdk/index.ts": "export function initialize() { return true; }\n",
	})
	defer server.Close()
	scope, err := server.DocumentationProjectScope("sdk", 10)
	if err != nil {
		t.Fatal(err)
	}
	path, hash, err := server.WriteProjectDocumentation("sdk", "architecture", scope.ScopeSHA256, "# SDK Architecture\n\nThe SDK exposes initialize().\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, ".oracode/docs/projects/") || hash == "" {
		t.Fatalf("unexpected project documentation result: %s %s", path, hash)
	}
	abs, err := server.idx.Policy.ResolveWorkspacePath(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "scope_sha256: "+scope.ScopeSHA256) || !strings.Contains(string(data), "verification: unverified") {
		t.Fatalf("project documentation missing provenance: %s", data)
	}
	if _, _, err := server.WriteProjectDocumentation("sdk", "architecture", scope.ScopeSHA256, "# Overwrite\n", "incorrect-hash"); err == nil {
		t.Fatal("expected optimistic concurrency check to reject stale document hash")
	}
	if err := os.WriteFile(filepath.Join(server.idx.Policy.WorkspaceRoot, "sdk", "index.ts"), []byte("export function initialize() { return false; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := server.WriteProjectDocumentation("sdk", "architecture", scope.ScopeSHA256, "# Stale\n", hash); err == nil {
		t.Fatal("expected changed source fingerprint to reject stale documentation")
	}
}
