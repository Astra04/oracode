package oracode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxDocumentationDraftBytes = 64 << 10

var documentationSlugInvalid = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// WriteDocumentationDraft stores documentation authored by the LLM, but only
// when the source still matches the hash returned by PrepareEditContext.
// Existing drafts require an optimistic-concurrency hash to prevent clobbering.
func (s *MCPServer) WriteDocumentationDraft(file, symbol, sourceHash, content, expectedDocHash string) (string, string, error) {
	if s == nil || s.idx == nil { return "", "", fmt.Errorf("workspace index unavailable") }
	file = filepath.ToSlash(filepath.Clean(strings.TrimSpace(file)))
	symbol = strings.TrimSpace(symbol)
	content = strings.TrimSpace(content)
	if file == "." || symbol == "" || content == "" { return "", "", fmt.Errorf("file, symbol and documentation content are required") }
	if len(content) > maxDocumentationDraftBytes { return "", "", fmt.Errorf("documentation content exceeds %d bytes", maxDocumentationDraftBytes) }
	if len(sourceHash) != 64 { return "", "", fmt.Errorf("source_sha256 must be a 64-character SHA-256 from prepare_edit_context") }

	sourcePath, err := s.idx.Policy.ResolveWorkspacePath(file)
	if err != nil { return "", "", err }
	source, err := os.ReadFile(sourcePath)
	if err != nil { return "", "", fmt.Errorf("read source: %w", err) }
	sourceSum := sha256.Sum256(source)
	actualSourceHash := hex.EncodeToString(sourceSum[:])
	if !strings.EqualFold(actualSourceHash, sourceHash) {
		return "", "", fmt.Errorf("source changed since preparation: expected %s, current %s; rerun prepare_edit_context", sourceHash, actualSourceHash)
	}

	fileSlug := documentationSlugInvalid.ReplaceAllString(strings.TrimSuffix(file, filepath.Ext(file)), "-")
	symbolSlug := documentationSlugInvalid.ReplaceAllString(symbol, "-")
	if len(fileSlug) > 100 { fileSlug = fileSlug[len(fileSlug)-100:] }
	if len(symbolSlug) > 80 { symbolSlug = symbolSlug[:80] }
	docRel := filepath.ToSlash(filepath.Join(".oracode", "docs", "symbols", fileSlug+"--"+symbolSlug+".md"))
	docPath, err := s.idx.Policy.ResolveWorkspacePathForWrite(docRel)
	if err != nil { return "", "", err }

	if existing, readErr := os.ReadFile(docPath); readErr == nil {
		if expectedDocHash == "" { return "", "", fmt.Errorf("documentation draft already exists; supply expected_doc_sha256 to update it safely") }
		sum := sha256.Sum256(existing)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), expectedDocHash) {
			return "", "", fmt.Errorf("documentation draft changed since it was read; retrieve the current draft before updating")
		}
	} else if !os.IsNotExist(readErr) {
		return "", "", fmt.Errorf("read existing documentation draft: %w", readErr)
	} else if expectedDocHash != "" {
		return "", "", fmt.Errorf("expected_doc_sha256 supplied but no existing documentation draft exists")
	}

	var doc strings.Builder
	doc.WriteString("---\n")
	doc.WriteString("status: draft\n")
	doc.WriteString("verification: unverified\n")
	doc.WriteString("source_file: " + strconv.Quote(file) + "\n")
	doc.WriteString("source_symbol: " + strconv.Quote(symbol) + "\n")
	doc.WriteString("source_sha256: " + actualSourceHash + "\n")
	doc.WriteString("generated_at: " + strconv.Quote(time.Now().UTC().Format(time.RFC3339)) + "\n")
	doc.WriteString("---\n\n")
	doc.WriteString("<!-- LLM-authored draft. Verify every behavioral claim against implementation and tests before treating as authoritative. -->\n\n")
	doc.WriteString(content)
	doc.WriteString("\n")

	if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil { return "", "", err }
	if err := atomicWriteFile(docPath, []byte(doc.String())); err != nil { return "", "", err }
	docSum := sha256.Sum256([]byte(doc.String()))
	return docRel, hex.EncodeToString(docSum[:]), nil
}
