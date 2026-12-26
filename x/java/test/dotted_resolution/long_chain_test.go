package dotted_resolution_test

import (
	"strings"
	"testing"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/resolve"
	jtest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestLongDottedNameResolvesQuickly 保护长点分名的解析复杂度。
// 点分嵌套解析会对每个前缀递归求值；未记忆化时 n 段名退化为 2^(n-1)，
// 真实仓库中 200+ 字符的点分文本（几十段）会让分析无限期挂起。
func TestLongDottedNameResolvesQuickly(t *testing.T) {
	const rel = "dotted_resolution/long_chain/LongChain.java"
	paths := jtest.ResolvePaths(t, "dotted_resolution/long_chain")
	gc := jtest.RunCollection(t, jtest.TestDataDir, paths)
	fc, ok := gc.FileContext(rel)
	if !ok {
		t.Fatalf("file context not found: %s", rel)
	}

	symbol := strings.Join([]string{
		"a", "b", "c", "d", "e", "f", "g", "h", "i", "j",
		"k", "l", "m", "n", "o", "p", "q", "r", "s", "t",
		"u", "v", "w", "x", "y", "z", "aa", "bb", "cc", "dd",
	}, ".")

	done := make(chan []*core.DefinitionEntry, 1)
	go func() {
		done <- resolve.PreciseResolveType(gc, fc, symbol)
	}()

	select {
	case defs := <-done:
		if len(defs) != 0 {
			t.Fatalf("unexpected resolution for %q: %d defs", symbol, len(defs))
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("PreciseResolveType did not finish within 5s for %d-segment dotted name", strings.Count(symbol, ".")+1)
	}

	// 记忆化不得破坏可解析点分名的语义：多级嵌套类型仍须命中。
	nested := "dotted_resolution.long_chain.LongChain.Outer.Middle.Inner"
	defs := resolve.PreciseResolveType(gc, fc, nested)
	if len(defs) != 1 || defs[0].Element.QualifiedName != nested {
		t.Fatalf("nested resolution failed for %q: %+v", nested, defs)
	}
}
