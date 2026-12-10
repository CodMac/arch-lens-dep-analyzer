package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// TestCleanTypeText 锁定 Clean 对泛型/通配符/前缀的清洗口径。
// 回归点：泛型内部的 `? super X` / `? extends X` 不得截断整串，
// 否则 `ServiceHelper<..., Set<? super SomeEnum>>` 会被误解析为 SomeEnum。
func TestCleanTypeText(t *testing.T) {
	cases := map[string]string{
		"ServiceHelper<SomeUtility, HashMap<?, Set<? super SomeEnum>>>": "ServiceHelper",
		"Map<String,List<Integer>>":                                     "Map",
		"Class<?>[]":                                                    "Class",
		"Class<?>...":                                                   "Class",
		"? super SomeEnum":                                              "SomeEnum",
		"? extends Number":                                              "Number",
		"extends ServiceHelper<Foo>":                                    "ServiceHelper",
		"new ExtrasBomVerifier()":                                       "ExtrasBomVerifier",
		"java.util.List":                                                "java.util.List",
	}
	for in, want := range cases {
		if got := helper.Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}
