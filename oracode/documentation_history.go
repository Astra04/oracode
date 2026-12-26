package oracode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const defaultDocumentationHistoryLimit = 30
const maxDocumentationHistoryLimit = 100

type DocumentationProjectContext struct {
	Scope          string                    `json:"scope"`
	ScopeSHA256    string                    `json:"scope_sha256"`
	GeneratedAt    string                    `json:"generated_at"`
	SourceFiles    []DocumentationSourceFile `json:"source_files,omitempty"`
	SourceCount    int                       `json:"source_count"`
	ExtensionCounts map[string]int           `json:"extension_counts,omitempty"`
	Commits        []DocumentationCommit     `json:"commits,omitempty"`
	GitAvailable   bool                      `json:"git_available"`
	Warnings       []string                  `json:"warnings,omitempty"`
}

type DocumentationSourceFile struct {
	Path      string `json:"path"`
	Language  string `json:"language"`
	Extension string `json:"extension"`
	SHA256    string `json:"sha256"`
}

type DocumentationCommit struct {
	Hash      string   `json:"hash"`
	Date      string   `json:"date"`
	Author    string   `json:"author"`
	Subject   string   `json:"subject"`
	Changes   []string `json:"changes,omitempty"`
}

// DocumentationProjectScope builds a bounded source inventory and Git change
// timeline for a workspace or subdirectory. Git history is evidence of change,
// not proof of intent; commit messages and diffs must be interpreted cautiously.
func (s *MCPServer) DocumentationProjectScope(scope string, limit int) (*DocumentationProjectContext, error) {
	if s == nil || s.idx == nil {
		return nil, fmt.Errorf("workspace index unavailable")
	}
	scope = filepath.ToSlash(filepath.Clean(strings.TrimSpace(scope)))
	if scope == "" {
		scope = "."
	}
	if scope != "." {
		if _, err := s.idx.Policy.ResolveWorkspacePath(scope); err != nil {
			return nil, err
		}
	}
	if limit <= 0 {
		limit = defaultDocumentationHistoryLimit
	}
	if limit > maxDocumentationHistoryLimit {
		limit = maxDocumentationHistoryLimit
	}
	result := &DocumentationProjectContext{
		Scope: scope, GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		ExtensionCounts: make(map[string]int),
	}
	root := s.idx.Policy.WorkspaceRoot
	target := root
	if scope != "." {
		var err error
		target, err = s.idx.Policy.ResolveWorkspacePath(scope)
		if err != nil {
			return nil, err
		}
	}
	walkErr := filepath.WalkDir(target, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("cannot inspect %s: %v", path, walkErr))
			return nil
		}
		if entry.IsDir() {
			if path != target && defaultDocumentationSkipDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		lang, ok := DetectOraLanguage(path)
		if !ok {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("cannot hash %s: %v", rel, readErr))
			return nil
		}
		fileSum := sha256.Sum256(data)
		result.SourceFiles = append(result.SourceFiles, DocumentationSourceFile{
			Path: filepath.ToSlash(rel), Language: string(lang), Extension: ext, SHA256: hex.EncodeToString(fileSum[:]),
		})
		result.ExtensionCounts[ext]++
		result.SourceCount++
		return nil
	})
	if walkErr != nil {
		result.Warnings = append(result.Warnings, "source inventory incomplete: "+walkErr.Error())
	}
	sort.Slice(result.SourceFiles, func(i, j int) bool { return result.SourceFiles[i].Path < result.SourceFiles[j].Path })
	scopeHash := sha256.New()
	for _, file := range result.SourceFiles {
		_, _ = fmt.Fprintf(scopeHash, "%s\x00%s\n", file.Path, file.SHA256)
	}
	result.ScopeSHA256 = hex.EncodeToString(scopeHash.Sum(nil))

	args := []string{"-C", root, "log", "--date=iso-strict", "--pretty=format:%H%x1f%ad%x1f%an%x1f%s", "--name-status", "-n", fmt.Sprint(limit)}
	if scope != "." {
		args = append(args, "--", filepath.FromSlash(scope))
	} else {
		args = append(args, "--")
	}
	cmd := exec.Command("git", args...)
	output, err := cmd.Output()
	if err != nil {
		result.Warnings = append(result.Warnings, "Git history unavailable: "+err.Error())
		return result, nil
	}
	result.GitAvailable = true
	result.Commits = parseDocumentationGitLog(string(output))
	if len(result.Commits) == 0 {
		result.Warnings = append(result.Warnings, "No Git commits were returned for this scope; the directory may be untracked or outside a Git worktree.")
	}
	return result, nil
}

func parseDocumentationGitLog(raw string) []DocumentationCommit {
	var commits []DocumentationCommit
	var current *DocumentationCommit
	for _, line := range strings.Split(raw, "\n") {
		if strings.Contains(line, "\x1f") {
			parts := strings.SplitN(line, "\x1f", 4)
			if len(parts) != 4 {
				current = nil
				continue
			}
			commits = append(commits, DocumentationCommit{Hash: parts[0], Date: parts[1], Author: parts[2], Subject: parts[3]})
			current = &commits[len(commits)-1]
			continue
		}
		if current == nil {
			continue
		}
		line = strings.TrimSpace(line)
		if line != "" {
			current.Changes = append(current.Changes, line)
		}
	}
	return commits
}
