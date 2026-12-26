package oracode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadStructuredTypeScriptFunction(t *testing.T) {
	root:=t.TempDir()
	src:="export function processOrder(orderId: string): string {\n  return orderId.trim()\n}\n"
	if err:=os.WriteFile(filepath.Join(root,"sample.ts"),[]byte(src),0600); err!=nil { t.Fatal(err) }
	idx,err:=NewIndex(DefaultSecurityPolicy(root))
	if err!=nil { t.Fatal(err) }
	got,err:=NewSurgicalOps(idx).SymbolBody("sample.ts","processOrder")
	if err!=nil { t.Fatal(err) }
	if !strings.Contains(got,"return orderId.trim()") || !strings.HasPrefix(got,"function processOrder") {
		t.Fatalf("expected exact function declaration, got %q",got)
	}
}

func TestReadStructuredVueScriptSymbol(t *testing.T) {
	root:=t.TempDir()
	src:="<template><div>hello</div></template>\n<script setup lang=\"ts\">\nfunction refreshCart() { return true }\n</script>\n<style>.x { color: red }</style>"
	if err:=os.WriteFile(filepath.Join(root,"Widget.vue"),[]byte(src),0600); err!=nil { t.Fatal(err) }
	idx,err:=NewIndex(DefaultSecurityPolicy(root))
	if err!=nil { t.Fatal(err) }
	got,err:=NewSurgicalOps(idx).SymbolBody("Widget.vue","refreshCart")
	if err!=nil { t.Fatal(err) }
	if !strings.Contains(got,"function refreshCart") || strings.Contains(got,"<template>") {
		t.Fatalf("expected only the script declaration, got %q",got)
	}
}
