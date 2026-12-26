package oracode

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	maxDocumentationFileBytes = 1 << 20
	maxDocumentationMatches   = 8
	maxDocumentationSnippet   = 2400
)

type DocumentationContext struct {
	Status             string               `json:"status"`
	ScannedFiles       int                  `json:"scanned_files"`
	Matches            []DocumentationMatch `json:"matches,omitempty"`
	UnsupportedFormats []string             `json:"unsupported_formats,omitempty"`
	Assessment         string               `json:"assessment"`
}

type DocumentationMatch struct {
	File       string `json:"file"`
	Extension  string `json:"extension"`
	Score      int    `json:"relevance_score"`
	MatchCount int    `json:"match_count"`
	StaleHint  string `json:"stale_hint"`
	Snippet    string `json:"snippet"`
	SHA256     string `json:"sha256"`
	SourceBound bool `json:"source_bound,omitempty"`
	FreshnessStatus string `json:"freshness_status,omitempty"`
	Verification string `json:"verification,omitempty"`
}

// collectDocumentationContext searches bounded, text-readable project artefacts.
// It deliberately labels relevance and freshness as heuristic rather than fact.
func collectDocumentationContext(root, sourceFile, symbol, signature string, refs []ReferenceSite, sourceAbs, sourceHash string) DocumentationContext {
	result := DocumentationContext{Status: "missing", Assessment: "No matching documentation was found. This is a documentation gap, not evidence that the behavior is undocumented elsewhere."}
	sourceInfo, _ := os.Stat(sourceAbs)
	sourceBase := strings.TrimSuffix(filepath.Base(sourceFile), filepath.Ext(sourceFile))
	terms := []string{symbol, sourceBase}
	for _, ref := range refs {
		base := strings.TrimSuffix(filepath.Base(ref.File), filepath.Ext(ref.File))
		if base != "" && base != sourceBase { terms = append(terms, base) }
	}
	terms = uniqueStringsNonEmpty(terms)
	textExt := map[string]bool{".md":true, ".mdx":true, ".rst":true, ".txt":true, ".adoc":true, ".asciidoc":true, ".html":true, ".htm":true, ".yaml":true, ".yml":true, ".json":true, ".toml":true, ".xml":true, ".proto":true, ".graphql":true, ".gql":true}
	binaryExt := map[string]bool{".pdf":true, ".doc":true, ".docx":true, ".odt":true, ".ppt":true, ".pptx":true, ".xls":true, ".xlsx":true}
	unsupported := map[string]bool{}
	type ranked struct { match DocumentationMatch }
	var rankedMatches []ranked
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil { return nil }
		rel, err := filepath.Rel(root, path)
		if err != nil { return nil }
		if entry.IsDir() {
			if rel != "." && defaultDocumentationSkipDir(entry.Name()) { return filepath.SkipDir }
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if binaryExt[ext] { unsupported[ext] = true; return nil }
		if !textExt[ext] || !isDocumentationCandidatePath(rel) { return nil }
		result.ScannedFiles++
		info, err := entry.Info()
		if err != nil || info.Size() > maxDocumentationFileBytes { return nil }
		data, err := os.ReadFile(path)
		if err != nil || !isLikelyText(data) { return nil }
		lower := strings.ToLower(string(data))
		score, count := 0, 0
		for _, term := range terms {
			term = strings.ToLower(strings.TrimSpace(term))
			if len(term) < 2 { continue }
			n := countTermOccurrences(lower, term)
			if n > 0 { count += n; if term == strings.ToLower(symbol) { score += 12 } else { score += 5 }; if n > 5 { score += 2 } }
		}
		if score == 0 { return nil }
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		var snippets []string
		for i, line := range lines {
			ll, matched := strings.ToLower(line), false
			for _, term := range terms { if len(term) >= 2 && containsIdentifier(ll, strings.ToLower(term)) { matched = true; break } }
			if matched {
				start, end := i-1, i+2
				if start < 0 { start = 0 }; if end > len(lines) { end = len(lines) }
				snippets = append(snippets, strings.Join(lines[start:end], "\n"))
				i = end-1
				if len(snippets) >= 3 { break }
			}
		}
		snippet := strings.Join(snippets, "\n---\n")
		if len(snippet) > maxDocumentationSnippet { snippet = snippet[:maxDocumentationSnippet] + "\n[snippet truncated]" }
		staleHint := "unknown"
		if sourceInfo != nil {
			if info.ModTime().Before(sourceInfo.ModTime()) { staleHint = "documentation predates source file (possible staleness; not proof)" } else { staleHint = "documentation is not older than source file; semantic freshness still unverified" }
		}
		frontmatter := parseDocumentationFrontmatter(string(data))
		docSource := strings.Trim(filepath.ToSlash(frontmatter["source_file"]), "\"'")
		docSymbol := strings.Trim(frontmatter["source_symbol"], "\"'")
		docSourceHash := strings.Trim(frontmatter["source_sha256"], "\"'")
		bound := docSource != "" && filepath.ToSlash(filepath.Clean(docSource)) == filepath.ToSlash(filepath.Clean(sourceFile)) && docSymbol == symbol && docSourceHash != ""
		freshness := ""
		if bound {
			if strings.EqualFold(docSourceHash, sourceHash) {
				freshness = "current_unverified"
				staleHint = "source fingerprint matches; documentation remains unverified until reviewed against code and tests"
			} else {
				freshness = "stale"
				staleHint = "documented source fingerprint differs from current source; refresh this documentation"
			}
		}
		sum := sha256.Sum256(data)
		rankedMatches = append(rankedMatches, ranked{DocumentationMatch{File:filepath.ToSlash(rel), Extension:ext, Score:score, MatchCount:count, StaleHint:staleHint, Snippet:snippet, SHA256:hex.EncodeToString(sum[:]), SourceBound:bound, FreshnessStatus:freshness, Verification:frontmatter["verification"]}})
		return nil
	})
	sort.Slice(rankedMatches, func(i,j int) bool {
		if rankedMatches[i].match.Score == rankedMatches[j].match.Score { return rankedMatches[i].match.File < rankedMatches[j].match.File }
		return rankedMatches[i].match.Score > rankedMatches[j].match.Score
	})
	for ext := range unsupported { result.UnsupportedFormats = append(result.UnsupportedFormats, ext) }
	sort.Strings(result.UnsupportedFormats)
	if len(rankedMatches) > maxDocumentationMatches { rankedMatches = rankedMatches[:maxDocumentationMatches] }
	for _, item := range rankedMatches { result.Matches = append(result.Matches, item.match) }
	if len(result.Matches) > 0 {
		result.Status = "found_unverified"
		result.Assessment = "Relevant documentation passages were found and ranked by symbol/file-name matches. Relevance is heuristic; confirm claims against current code and contracts before relying on them."
		for _, m := range result.Matches { if m.FreshnessStatus == "stale" || strings.HasPrefix(m.StaleHint, "documentation predates") { result.Status = "possibly_stale"; break } }
	}
	if len(result.UnsupportedFormats) > 0 { result.Assessment += " Binary PDF/office documents were detected but not parsed; a safe text-extraction adapter is needed to use their contents." }
	return result
}


func parseDocumentationFrontmatter(content string) map[string]string {
	values := make(map[string]string)
	content = strings.TrimPrefix(strings.ReplaceAll(content, "\r\n", "\n"), "\ufeff")
	if !strings.HasPrefix(content, "---\n") {
		return values
	}
	end := strings.Index(content[4:], "\n---")
	if end < 0 {
		return values
	}
	frontmatter := content[4 : 4+end]
	for _, line := range strings.Split(frontmatter, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if unquoted, err := strconv.Unquote(value); err == nil {
			value = unquoted
		} else {
			value = strings.Trim(value, "\"'")
		}
		if key != "" {
			values[key] = value
		}
	}
	return values
}

func defaultDocumentationSkipDir(name string) bool {
	switch strings.ToLower(name) {
	case ".git", "node_modules", "vendor", "dist", "build", "coverage", ".next", ".nuxt", "target", "state", "cache":
		return true
	default:
		return false
	}
}

func uniqueStringsNonEmpty(values []string) []string {
	seen := map[string]bool{}
	out := make([]string,0,len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] { seen[value] = true; out = append(out,value) }
	}
	return out
}

func isLikelyText(data []byte) bool {
	for _, b := range data { if b == 0 { return false } }
	return true
}

func containsIdentifier(text, term string) bool {
	for offset := 0; offset < len(text); {
		i := strings.Index(text[offset:], term)
		if i < 0 { return false }
		start := offset + i
		end := start + len(term)
		leftOK := start == 0 || !isIdentifierByte(text[start-1])
		rightOK := end >= len(text) || !isIdentifierByte(text[end])
		if leftOK && rightOK { return true }
		offset = start + 1
	}
	return false
}

func countTermOccurrences(text, term string) int {
	count := 0
	for offset := 0; offset < len(text); {
		i := strings.Index(text[offset:], term)
		if i < 0 { break }
		start := offset + i
		end := start + len(term)
		if (start == 0 || !isIdentifierByte(text[start-1])) && (end >= len(text) || !isIdentifierByte(text[end])) { count++ }
		offset = start + len(term)
	}
	return count
}

func isIdentifierByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func isDocumentationCandidatePath(rel string) bool {
	normalized := filepath.ToSlash(rel)
	base := strings.ToLower(filepath.Base(normalized))
	if strings.HasPrefix(normalized, ".oracode/") {
		if strings.HasSuffix(base, "_graph.json") || base == "module_map.json" || base == "ast_index.json" { return false }
	}
	return true
}
