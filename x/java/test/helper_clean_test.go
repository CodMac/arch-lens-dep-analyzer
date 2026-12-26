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
		// type-use 注解可出现在继承子句/泛型实参/数组维度上，必须剥离后再取类型名。
		"@Marker Base":             "Base",
		"@a.b.Marker Base<String>": "Base",
		"Foo<@Marker Bar>":         "Foo",
		"String @Marker []":        "String",
		"extends @Marker Base":     "Base",
	}
	for in, want := range cases {
		if got := helper.Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestArraySuffixHelpers 锁定数组维度拆分与「保留数组」清洗口径。
// 数组维度是 Java 重载签名的一部分，Clean 会剥掉，必须用 CleanPreserveArray。
func TestArraySuffixHelpers(t *testing.T) {
	splitCases := []struct{ in, base, suffix string }{
		{"byte[]", "byte", "[]"},
		{"String [][]", "String", "[][]"},
		{"int [ ] [ ]", "int", "[][]"},
		{"List<String>[]", "List<String>", "[]"},
		{"Map<String,List<Int>>[][]", "Map<String,List<Int>>", "[][]"},
		{"String", "String", ""},
		{"", "", ""},
	}
	for _, c := range splitCases {
		base, suffix := helper.SplitArraySuffix(c.in)
		if base != c.base || suffix != c.suffix {
			t.Errorf("SplitArraySuffix(%q) = (%q,%q), want (%q,%q)", c.in, base, suffix, c.base, c.suffix)
		}
	}

	cleanCases := map[string]string{
		"byte[]":                    "byte[]",
		"String [][]":               "String[][]",
		"Class<?>[]":                "Class[]",
		"Map<String,List<Int>>[][]": "Map[][]",
		"String[]...":               "String[]",
		"Object...":                 "Object",
		"List<String>":              "List",
		"String @Marker []":         "String[]",
		"@Marker byte[]":            "byte[]",
	}
	for in, want := range cleanCases {
		if got := helper.CleanPreserveArray(in); got != want {
			t.Errorf("CleanPreserveArray(%q) = %q, want %q", in, got, want)
		}
	}
}
