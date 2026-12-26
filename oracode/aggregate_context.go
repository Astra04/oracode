package oracode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type EditContext struct {
	Symbol              string           `json:"symbol"`
	File                string           `json:"file"`
	Language            Language         `json:"language,omitempty"`
	DefinitionKind      string           `json:"definition_kind,omitempty"`
	DefinitionLine      int              `json:"definition_line,omitempty"`
	DefinitionCandidates int             `json:"definition_candidates"`
	Imports             []string         `json:"imports,omitempty"`
	FileSHA256          string           `json:"file_sha256,omitempty"`
	Signature           string           `json:"signature"`
	Body                string           `json:"body"`
	References          []ReferenceSite  `json:"references,omitempty"`
	AffectedFiles       []string         `json:"affected_files,omitempty"`
	Verification        []string         `json:"verification,omitempty"`
	BlastRadius         *BlastRadiusNode `json:"blast_radius,omitempty"`
	Module              *ModuleSummary   `json:"module_summary,omitempty"`
	Documentation       DocumentationContext `json:"documentation"`
	IndexFresh          bool             `json:"index_fresh"`
	ReadyToEdit         bool             `json:"ready_to_edit"`
	Warnings            []string         `json:"warnings,omitempty"`
}

type ReferenceSite struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Kind string `json:"kind,omitempty"`
}

// PrepareEditContext returns a pre-edit evidence packet. It fails closed when
// the requested file does not contain exactly one indexed definition of the
// requested symbol. An empty reference list is never proof of no consumers.
func (s *MCPServer) PrepareEditContext(file, symbol, moduleName string, depth int) (*EditContext, error) {
	if s == nil || s.idx == nil {
		return nil, fmt.Errorf("index unavailable")
	}
	file = filepath.ToSlash(filepath.Clean(strings.TrimSpace(file)))
	symbol = strings.TrimSpace(symbol)
	if file == "." || symbol == "" {
		return nil, fmt.Errorf("file and symbol are required")
	}
	ctx := &EditContext{Symbol: symbol, File: file, IndexFresh: !s.idx.IndexingActive.Load()}
	lang, ok := DetectOraLanguage(file)
	if ok {
		ctx.Language = lang
	} else {
		ctx.Warnings = append(ctx.Warnings, "unregistered file language; verification may be incomplete")
	}

	abs, err := s.idx.Policy.ResolveWorkspacePath(file)
	if err != nil {
		return nil, err
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("read target file: %w", err)
	}
	sum := sha256.Sum256(src)
	ctx.FileSHA256 = hex.EncodeToString(sum[:])

	cleanPath := func(p string) string {
		if filepath.IsAbs(p) {
			if rel, err := filepath.Rel(s.idx.Policy.WorkspaceRoot, p); err == nil {
				p = rel
			}
		}
		return filepath.ToSlash(filepath.Clean(p))
	}
	var definitions []*Symbol
	for _, def := range s.idx.FindDefinitions(symbol) {
		if def != nil && cleanPath(def.File) == file {
			definitions = append(definitions, def)
		}
	}
	ctx.DefinitionCandidates = len(definitions)
	if len(definitions) == 0 {
		return nil, fmt.Errorf("symbol %q has no indexed definition in %s; reindex the file and confirm the symbol location", symbol, file)
	}
	if len(definitions) > 1 {
		return nil, fmt.Errorf("symbol %q has %d indexed definitions in %s; specify a unique declaration before preparing an edit", symbol, len(definitions), file)
	}
	def := definitions[0]
	ctx.DefinitionLine = def.Line
	ctx.DefinitionKind = def.Kind
	if ctx.Language == "" {
		ctx.Language = def.Language
	}
	// Imports are indexed on the file-level _module_ record rather than
	// copied onto each individual definition.
	for _, moduleSymbol := range s.idx.FindDefinitions("_module_") {
		if moduleSymbol != nil && cleanPath(moduleSymbol.File) == file {
			ctx.Imports = append([]string(nil), moduleSymbol.Imports...)
			break
		}
	}
	sort.Strings(ctx.Imports)

	ops := NewSurgicalOps(s.idx)
	if sig, e := ops.SymbolSignature(file, symbol); e == nil {
		ctx.Signature = sig
	} else {
		ctx.Warnings = append(ctx.Warnings, fmt.Sprintf("signature unavailable: %v", e))
	}
	if body, e := ops.SymbolBody(file, symbol); e == nil {
		ctx.Body = body
	} else {
		ctx.Warnings = append(ctx.Warnings, fmt.Sprintf("body unavailable: %v", e))
	}

	if depth <= 0 {
		depth = 3
	}
	if depth > 6 {
		depth = 6
		ctx.Warnings = append(ctx.Warnings, "blast-radius depth capped at 6")
	}
	if radius, e := s.ReverseChain(symbol, depth); e == nil {
		ctx.BlastRadius = radius
		if radius != nil && len(s.idx.FindDefinitions(symbol)) > 1 {
			ctx.Warnings = append(ctx.Warnings, "blast radius includes same-named symbols from other files; inspect definition identity")
		}
	} else {
		ctx.Warnings = append(ctx.Warnings, fmt.Sprintf("blast radius incomplete: %v", e))
	}

	affected := map[string]bool{file: true}
	for _, ref := range s.findRefs(symbol) {
		if ref == nil {
			continue
		}
		refFile := cleanPath(ref.File)
		ctx.References = append(ctx.References, ReferenceSite{File: refFile, Line: ref.Line, Kind: ref.Kind})
		affected[refFile] = true
	}
	for f := range affected {
		ctx.AffectedFiles = append(ctx.AffectedFiles, f)
	}
	sort.Strings(ctx.AffectedFiles)
	sort.Slice(ctx.References, func(i, j int) bool {
		if ctx.References[i].File == ctx.References[j].File {
			return ctx.References[i].Line < ctx.References[j].Line
		}
		return ctx.References[i].File < ctx.References[j].File
	})

	ctx.Verification = editVerificationHints(s.idx.Policy.WorkspaceRoot, ctx.Language, file)
	if moduleName != "" {
		if summary, e := s.ModuleSummary(moduleName); e == nil {
			ctx.Module = summary
		} else {
			ctx.Warnings = append(ctx.Warnings, fmt.Sprintf("module summary unavailable: %v", e))
		}
	}
	ctx.Documentation = collectDocumentationContext(s.idx.Policy.WorkspaceRoot, file, symbol, ctx.Signature, ctx.References, abs, ctx.FileSHA256)
	if ctx.Documentation.Status == "missing" {
		ctx.Warnings = append(ctx.Warnings, "no matching project documentation found; document the behavior and contracts after verification")
	} else if ctx.Documentation.Status == "possibly_stale" {
		ctx.Warnings = append(ctx.Warnings, "related documentation predates the current source file; treat it as potentially stale and verify against code")
	}
	if len(ctx.References) == 0 {
		ctx.Warnings = append(ctx.Warnings, "no indexed references found; dynamic/runtime consumers may still exist")
	}
	if !ctx.IndexFresh {
		ctx.Warnings = append(ctx.Warnings, "indexing is active; dependency and reference results may be stale")
	}
	if ctx.Signature == "" && ctx.Body == "" {
		return nil, fmt.Errorf("could not resolve source for symbol %q in %s", symbol, file)
	}
	ctx.ReadyToEdit = ctx.IndexFresh && ctx.DefinitionCandidates == 1 && ctx.Signature != "" && ctx.Body != ""
	if !ctx.ReadyToEdit {
		ctx.Warnings = append(ctx.Warnings, "context is incomplete or stale; do not edit until the source and index are refreshed")
	}
	return ctx, nil
}

func editVerificationHints(root string, lang Language, file string) []string {
	var hints []string
	switch lang {
	case LanguageGo:
		hints = []string{"gofmt -w " + file, "go test ./...", "go vet ./..."}
	case LanguageTypeScript, LanguageTSX, LanguageJavaScript, LanguageVue:
		if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
			hints = append(hints, "inspect package.json scripts; run the owning package's typecheck, tests and build")
			if lang == LanguageTypeScript || lang == LanguageTSX {
				hints = append(hints, "npx tsc --noEmit (when configured)")
			}
			if lang == LanguageVue {
				hints = append(hints, "vue-tsc --noEmit and the configured Vite build (when available)")
			}
		} else {
			hints = append(hints, "locate the owning frontend package before selecting typecheck, test and build commands")
		}
	case LanguageSQL:
		hints = append(hints, "validate migration order, schema compatibility and dependent queries")
	default:
		hints = append(hints, "select checks from the owning project's configuration")
	}
	return hints
}
