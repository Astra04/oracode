package oracode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxProjectDocumentationBytes = 256 << 10

// WriteProjectDocumentation persists one page in a project documentation set.
// The page is bound to a source inventory fingerprint from
// scalpel_documentation_project_scope, and overwrites use optimistic concurrency.
func (s *MCPServer) WriteProjectDocumentation(scope, name, scopeHash, content, expectedDocHash string) (string, string, error) {
	if s == nil || s.idx == nil {
		return "", "", fmt.Errorf("workspace index unavailable")
	}
	scope = filepath.ToSlash(filepath.Clean(strings.TrimSpace(scope)))
	if scope == "" {
		scope = "."
	}
	name = strings.TrimSpace(name)
	content = strings.TrimSpace(content)
	if name == "" || content == "" {
		return "", "", fmt.Errorf("documentation name and content are required")
	}
	if len(content) > maxProjectDocumentationBytes {
		return "", "", fmt.Errorf("project documentation exceeds %d bytes", maxProjectDocumentationBytes)
	}
	if len(scopeHash) != 64 {
		return "", "", fmt.Errorf("scope_sha256 must be the 64-character fingerprint from scalpel_documentation_project_scope")
	}
	current, err := s.DocumentationProjectScope(scope, 1)
	if err != nil {
		return "", "", err
	}
	if !strings.EqualFold(current.ScopeSHA256, scopeHash) {
		return "", "", fmt.Errorf("source scope changed since documentation planning: expected %s, current %s; rerun scalpel_documentation_project_scope", scopeHash, current.ScopeSHA256)
	}
	scopeSlug := documentationSlugInvalid.ReplaceAllString(strings.Trim(scope, "./"), "-")
	if scopeSlug == "" {
		scopeSlug = "workspace"
	}
	nameSlug := documentationSlugInvalid.ReplaceAllString(strings.TrimSuffix(name, filepath.Ext(name)), "-")
	if len(scopeSlug) > 100 {
		scopeSlug = scopeSlug[:100]
	}
	if len(nameSlug) > 100 {
		nameSlug = nameSlug[:100]
	}
	docRel := filepath.ToSlash(filepath.Join(".oracode", "docs", "projects", scopeSlug, nameSlug+".md"))
	docPath, err := s.idx.Policy.ResolveWorkspacePathForWrite(docRel)
	if err != nil {
		return "", "", err
	}
	if existing, readErr := os.ReadFile(docPath); readErr == nil {
		if expectedDocHash == "" {
			return "", "", fmt.Errorf("project documentation already exists; supply expected_doc_sha256 to update it safely")
		}
		sum := sha256.Sum256(existing)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), expectedDocHash) {
			return "", "", fmt.Errorf("project documentation changed since it was read; retrieve the current document before updating")
		}
	} else if !os.IsNotExist(readErr) {
		return "", "", fmt.Errorf("read existing project documentation: %w", readErr)
	} else if expectedDocHash != "" {
		return "", "", fmt.Errorf("expected_doc_sha256 supplied but no existing project document exists")
	}
	var doc strings.Builder
	doc.WriteString("---\n")
	doc.WriteString("status: draft\n")
	doc.WriteString("verification: unverified\n")
	doc.WriteString("scope: " + strconv.Quote(scope) + "\n")
	doc.WriteString("scope_sha256: " + current.ScopeSHA256 + "\n")
	doc.WriteString("generated_at: " + strconv.Quote(time.Now().UTC().Format(time.RFC3339)) + "\n")
	doc.WriteString("---\n\n")
	doc.WriteString("<!-- LLM-authored project documentation. Validate all claims against source, tests, runtime contracts and Git history before treating as authoritative. -->\n\n")
	doc.WriteString(content)
	doc.WriteString("\n")
	if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil {
		return "", "", err
	}
	if err := atomicWriteFile(docPath, []byte(doc.String())); err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(doc.String()))
	return docRel, hex.EncodeToString(sum[:]), nil
}
