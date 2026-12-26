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
	Symbol         string           `json:"symbol"`
	File           string           `json:"file"`
	Language       Language         `json:"language,omitempty"`
	DefinitionLine int              `json:"definition_line,omitempty"`
	FileSHA256     string           `json:"file_sha256,omitempty"`
	Signature      string           `json:"signature"`
	Body           string           `json:"body"`
	References     []ReferenceSite  `json:"references,omitempty"`
	AffectedFiles  []string         `json:"affected_files,omitempty"`
	Verification   []string         `json:"verification,omitempty"`
	BlastRadius    *BlastRadiusNode `json:"blast_radius,omitempty"`
	Module         *ModuleSummary   `json:"module_summary,omitempty"`
	Warnings       []string         `json:"warnings,omitempty"`
}

type ReferenceSite struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Kind string `json:"kind,omitempty"`
}

// PrepareEditContext returns a single pre-edit evidence packet. Missing
// dependency evidence is called out explicitly; it is never treated as proof
// that a symbol has no dynamic or runtime consumers.
func (s *MCPServer) PrepareEditContext(file, symbol, moduleName string, depth int) (*EditContext, error) {
	if s == nil || s.idx == nil { return nil, fmt.Errorf("index unavailable") }
	ctx := &EditContext{Symbol:symbol, File:filepath.ToSlash(filepath.Clean(file))}
	lang, ok := DetectOraLanguage(file)
	if ok { ctx.Language = lang } else { ctx.Warnings = append(ctx.Warnings,"unregistered file language; verification may be incomplete") }

	abs, err := s.idx.Policy.ResolveWorkspacePath(file)
	if err != nil { return nil, err }
	src, err := os.ReadFile(abs)
	if err != nil { return nil, fmt.Errorf("read target file: %w",err) }
	sum := sha256.Sum256(src)
	ctx.FileSHA256 = hex.EncodeToString(sum[:])

	for _, def := range s.idx.FindDefinitions(symbol) {
		if filepath.Clean(def.File)==filepath.Clean(file) || filepath.ToSlash(def.File)==filepath.ToSlash(file) {
			ctx.DefinitionLine=def.Line
			if ctx.Language=="" { ctx.Language=def.Language }
			break
		}
	}
	if ctx.DefinitionLine==0 { ctx.Warnings=append(ctx.Warnings,"symbol definition not confirmed in requested file; verify identity before editing") }

	ops:=NewSurgicalOps(s.idx)
	if sig,e:=ops.SymbolSignature(file,symbol); e==nil { ctx.Signature=sig } else { ctx.Warnings=append(ctx.Warnings,fmt.Sprintf("signature unavailable: %v",e)) }
	if body,e:=ops.SymbolBody(file,symbol); e==nil { ctx.Body=body } else { ctx.Warnings=append(ctx.Warnings,fmt.Sprintf("body unavailable: %v",e)) }

	if depth<=0 { depth=3 }
	if depth>6 { depth=6; ctx.Warnings=append(ctx.Warnings,"blast-radius depth capped at 6") }
	if radius,e:=s.ReverseChain(symbol,depth); e==nil { ctx.BlastRadius=radius } else { ctx.Warnings=append(ctx.Warnings,fmt.Sprintf("blast radius incomplete: %v",e)) }

	affected:=map[string]bool{ctx.File:true}
	for _,ref:=range s.findRefs(symbol) {
		ctx.References=append(ctx.References,ReferenceSite{File:ref.File,Line:ref.Line,Kind:ref.Kind})
		affected[filepath.ToSlash(filepath.Clean(ref.File))]=true
	}
	for f:=range affected { ctx.AffectedFiles=append(ctx.AffectedFiles,f) }
	sort.Strings(ctx.AffectedFiles)
	sort.Slice(ctx.References,func(i,j int)bool{ if ctx.References[i].File==ctx.References[j].File{return ctx.References[i].Line<ctx.References[j].Line};return ctx.References[i].File<ctx.References[j].File })

	ctx.Verification=editVerificationHints(s.idx.Policy.WorkspaceRoot,ctx.Language,file)
	if moduleName!="" {
		if summary,e:=s.ModuleSummary(moduleName); e==nil { ctx.Module=summary } else { ctx.Warnings=append(ctx.Warnings,fmt.Sprintf("module summary unavailable: %v",e)) }
	}
	if len(ctx.References)==0 { ctx.Warnings=append(ctx.Warnings,"no indexed references found; dynamic/runtime consumers may still exist") }
	if s.idx.IndexingActive.Load() { ctx.Warnings=append(ctx.Warnings,"indexing is active; dependency and reference results may be stale") }
	if ctx.Body=="" && ctx.Signature=="" { return nil,fmt.Errorf("could not resolve symbol %q in %s",symbol,file) }
	return ctx,nil
}

func editVerificationHints(root string, lang Language, file string) []string {
	var hints []string
	switch lang {
	case LanguageGo:
		hints=[]string{"gofmt -w "+file,"go test ./...","go vet ./..."}
	case LanguageTypeScript,LanguageTSX,LanguageJavaScript,LanguageVue:
		if _,err:=os.Stat(filepath.Join(root,"package.json")); err==nil {
			hints=append(hints,"inspect package.json scripts; run the owning package's typecheck, tests and build")
			if lang==LanguageTypeScript || lang==LanguageTSX { hints=append(hints,"npx tsc --noEmit (when configured)") }
			if lang==LanguageVue { hints=append(hints,"vue-tsc --noEmit and the configured Vite build (when available)") }
		} else { hints=append(hints,"locate the owning frontend package before selecting typecheck, test and build commands") }
	case LanguageSQL:
		hints=append(hints,"validate migration order, schema compatibility and dependent queries")
	default:
		hints=append(hints,"select checks from the owning project's configuration")
	}
	return hints
}

var _ = strings.TrimSpace
