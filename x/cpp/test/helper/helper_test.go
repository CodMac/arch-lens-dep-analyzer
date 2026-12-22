package helper_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// loadCases 从 x/cpp/testdata/helper 读取指定用例文件并反序列化。
func loadCases[T any](t *testing.T, name string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(testsupport.ReadBytes(t, "helper/"+name), &v); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return v
}

// TestTemplateArgsFunctionType 验证函数类型实参内的逗号不被当作分隔符（GAP-3）。
func TestTemplateArgsFunctionType(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Raw  string   `json:"raw"`
			Want []string `json:"want"`
		} `json:"cases"`
	}](t, "template_args_function_type.json")
	for _, c := range cases.Cases {
		if got := helper.TemplateArgs(c.Raw); !reflect.DeepEqual(got, c.Want) {
			t.Errorf("helper.TemplateArgs(%q) = %v, want %v", c.Raw, got, c.Want)
		}
	}
}

// TestBaseTypeNameExpressionType 验证 decltype/declval 等表达式型类型不产出类型名（GAP-2）。
func TestBaseTypeNameExpressionType(t *testing.T) {
	cases := loadCases[struct {
		ExpressionTypes []string `json:"expression_types"`
		QualifiedTypes  []struct {
			Raw  string `json:"raw"`
			Want string `json:"want"`
		} `json:"qualified_types"`
		NormalType struct {
			Raw  string `json:"raw"`
			Want string `json:"want"`
		} `json:"normal_type"`
	}](t, "base_type_name_expression_type.json")
	for _, s := range cases.ExpressionTypes {
		if got := helper.BaseTypeName(s); got != "" {
			t.Errorf("helper.BaseTypeName(%q) = %q, want empty", s, got)
		}
	}
	for _, c := range cases.QualifiedTypes {
		if got := helper.BaseTypeName(c.Raw); got != c.Want {
			t.Errorf("helper.BaseTypeName(%q) = %q, want %q", c.Raw, got, c.Want)
		}
	}
	if got := helper.BaseTypeName(cases.NormalType.Raw); got != cases.NormalType.Want {
		t.Errorf("BaseTypeName normal type = %q, want %s", got, cases.NormalType.Want)
	}
}

// TestBaseClassNameNested 验证嵌套基类保留 :: 限定段（不被截断成外层模板）。
func TestBaseClassNameNested(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Raw  string `json:"raw"`
			Want string `json:"want"`
		} `json:"cases"`
	}](t, "base_class_name_nested.json")
	for _, c := range cases.Cases {
		if got := helper.BaseClassName(c.Raw); got != c.Want {
			t.Errorf("helper.BaseClassName(%q) = %q, want %q", c.Raw, got, c.Want)
		}
	}
}

// TestBaseTypeNameFunctionType 验证函数类型/成员函数指针类型不产出类型名。
func TestBaseTypeNameFunctionType(t *testing.T) {
	cases := loadCases[struct {
		FunctionTypes []string `json:"function_types"`
	}](t, "base_type_name_function_type.json")
	for _, s := range cases.FunctionTypes {
		if got := helper.BaseTypeName(s); got != "" {
			t.Errorf("helper.BaseTypeName(%q) = %q, want empty", s, got)
		}
	}
}

// TestIsPrimitiveMSVC 验证 MSVC 定宽整数拼写被识别为基本类型。
func TestIsPrimitiveMSVC(t *testing.T) {
	cases := loadCases[struct {
		Primitive    []string `json:"primitive"`
		NotPrimitive []string `json:"not_primitive"`
	}](t, "is_primitive_msvc.json")
	for _, s := range cases.Primitive {
		if !helper.IsPrimitive(s) {
			t.Errorf("helper.IsPrimitive(%q) = false, want true", s)
		}
	}
	for _, s := range cases.NotPrimitive {
		if helper.IsPrimitive(s) {
			t.Errorf("helper.IsPrimitive(%q) = true, want false", s)
		}
	}
}

// TestIsPackExpansion 验证参数包展开识别。
func TestIsPackExpansion(t *testing.T) {
	cases := loadCases[struct {
		Pack    []string `json:"pack"`
		NotPack []string `json:"not_pack"`
	}](t, "is_pack_expansion.json")
	for _, s := range cases.Pack {
		if !helper.IsPackExpansion(s) {
			t.Errorf("helper.IsPackExpansion(%q) = false, want true", s)
		}
	}
	for _, s := range cases.NotPack {
		if helper.IsPackExpansion(s) {
			t.Errorf("helper.IsPackExpansion(%q) = true, want false", s)
		}
	}
}

// TestBaseTypeNameStripsTypename 验证依赖类型前缀 typename 不进入类型 QN。
func TestBaseTypeNameStripsTypename(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Raw  string `json:"raw"`
			Want string `json:"want"`
		} `json:"cases"`
	}](t, "base_type_name_strips_typename.json")
	for _, c := range cases.Cases {
		if got := helper.BaseTypeName(c.Raw); got != c.Want {
			t.Errorf("helper.BaseTypeName(%q) = %q, want %q", c.Raw, got, c.Want)
		}
	}
}

func TestIsDependentTemplateType(t *testing.T) {
	cases := loadCases[struct {
		Dependent    []string `json:"dependent"`
		NotDependent []string `json:"not_dependent"`
	}](t, "is_dependent_template_type.json")
	for _, s := range cases.Dependent {
		if !helper.IsDependentTemplateType(s) {
			t.Errorf("helper.IsDependentTemplateType(%q) = false, want true", s)
		}
	}
	for _, s := range cases.NotDependent {
		if helper.IsDependentTemplateType(s) {
			t.Errorf("helper.IsDependentTemplateType(%q) = true, want false", s)
		}
	}
}

func TestIsNonTypeTemplateArg(t *testing.T) {
	cases := loadCases[struct {
		NonType    []string `json:"non_type"`
		NotNonType []string `json:"not_non_type"`
	}](t, "is_non_type_template_arg.json")
	for _, s := range cases.NonType {
		if !helper.IsNonTypeTemplateArg(s) {
			t.Errorf("helper.IsNonTypeTemplateArg(%q) = false, want true", s)
		}
	}
	for _, s := range cases.NotNonType {
		if helper.IsNonTypeTemplateArg(s) {
			t.Errorf("helper.IsNonTypeTemplateArg(%q) = true, want false", s)
		}
	}
}

func TestIsValidQualifiedTypeName(t *testing.T) {
	cases := loadCases[struct {
		Valid   []string `json:"valid"`
		Invalid []string `json:"invalid"`
	}](t, "is_valid_qualified_type_name.json")
	for _, s := range cases.Valid {
		if !helper.IsValidQualifiedTypeName(s) {
			t.Errorf("helper.IsValidQualifiedTypeName(%q) = false, want true", s)
		}
	}
	for _, s := range cases.Invalid {
		if helper.IsValidQualifiedTypeName(s) {
			t.Errorf("helper.IsValidQualifiedTypeName(%q) = true, want false", s)
		}
	}
}

// TestStripTemplateArgsKeepSuffixGreaterEqual 回归：类型文本中出现比较运算符 `>=`
// （如 enable_if_t<(N >= 0), T>）时，`>=` 的 `>` 不得被当作模板右括号，否则模板
// 实参会提前闭合、残片（`= 0`）泄漏进结果。
func TestStripTemplateArgsKeepSuffixGreaterEqual(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Raw  string `json:"raw"`
			Want string `json:"want"`
		} `json:"cases"`
	}](t, "strip_template_args_keep_suffix_greater_equal.json")
	for _, c := range cases.Cases {
		got := helper.StripTemplateArgsKeepSuffix(c.Raw)
		if strings.Contains(got, "= 0") {
			t.Errorf("helper.StripTemplateArgsKeepSuffix(%q) leaked `= 0`: got %q", c.Raw, got)
		}
		if got != c.Want {
			t.Errorf("helper.StripTemplateArgsKeepSuffix(%q) = %q, want %q", c.Raw, got, c.Want)
		}
	}
}

// TestStripTemplateArgsGreaterEqual 回归：`>=` 不导致 StripTemplateArgs 提前闭合，
// 仍返回首个 `<` 之前的类型前缀（行为一致性保护）。
func TestStripTemplateArgsGreaterEqual(t *testing.T) {
	c := loadCases[struct {
		Raw  string `json:"raw"`
		Want string `json:"want"`
	}](t, "strip_template_args_greater_equal.json")
	if got := helper.StripTemplateArgs(c.Raw); got != c.Want {
		t.Errorf("helper.StripTemplateArgs(%q) = %q, want %s", c.Raw, got, c.Want)
	}
}

func TestIsFunctionPointerDeclType(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Decl string `json:"decl"`
			Want bool   `json:"want"`
		} `json:"cases"`
	}](t, "is_function_pointer_decl_type.json")
	for _, c := range cases.Cases {
		if got := helper.IsFunctionPointerDeclType(c.Decl); got != c.Want {
			t.Errorf("helper.IsFunctionPointerDeclType(%q) = %v, want %v", c.Decl, got, c.Want)
		}
	}
}

// TestFunctionPointerParamSigTemplateArgs 回归：函数指针签名参数中的模板实参必须被
// 剥离，同时保留其后的 `&`/`*` 后缀。
func TestFunctionPointerParamSigTemplateArgs(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Decl   string `json:"decl"`
			Params string `json:"params"`
		} `json:"cases"`
	}](t, "function_pointer_param_sig_template_args.json")
	for _, c := range cases.Cases {
		if got := helper.FunctionPointerParamSig(c.Decl); got != c.Params {
			t.Errorf("helper.FunctionPointerParamSig(%q) = %q, want %q", c.Decl, got, c.Params)
		}
	}
}

func TestFunctionPointerSignature(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Decl   string `json:"decl"`
			Sig    string `json:"sig"`
			Params string `json:"params"`
		} `json:"cases"`
	}](t, "function_pointer_signature.json")
	for _, c := range cases.Cases {
		if got := helper.FunctionPointerSignature(c.Decl); got != c.Sig {
			t.Errorf("helper.FunctionPointerSignature(%q) = %q, want %q", c.Decl, got, c.Sig)
		}
		if got := helper.FunctionPointerParamSig(c.Decl); got != c.Params {
			t.Errorf("helper.FunctionPointerParamSig(%q) = %q, want %q", c.Decl, got, c.Params)
		}
	}
}

// TestFunctionPointerSignatureStripsComments 回归：函数指针参数列表中的 `//`
// 行注释与 `/* */` 块注释必须被剥离，不得进入签名（METHOD QN 与 field.signature）。
// 例：`bool(*)( // 说明\n const int&, char* p)` → `bool(const int&,char*)`。
func TestFunctionPointerSignatureStripsComments(t *testing.T) {
	cases := loadCases[struct {
		Cases []struct {
			Decl   string `json:"decl"`
			Sig    string `json:"sig"`
			Params string `json:"params"`
		} `json:"cases"`
		Forbidden []string `json:"forbidden"`
	}](t, "function_pointer_signature_strips_comments.json")
	for _, c := range cases.Cases {
		sig := helper.FunctionPointerSignature(c.Decl)
		params := helper.FunctionPointerParamSig(c.Decl)
		if sig != c.Sig {
			t.Errorf("helper.FunctionPointerSignature(%q) = %q, want %q", c.Decl, sig, c.Sig)
		}
		if params != c.Params {
			t.Errorf("helper.FunctionPointerParamSig(%q) = %q, want %q", c.Decl, params, c.Params)
		}
		for _, text := range []string{sig, params} {
			for _, forbidden := range cases.Forbidden {
				if strings.Contains(text, forbidden) {
					t.Errorf("comment text %q leaked into signature %q (from %q)", forbidden, text, c.Decl)
				}
			}
		}
	}
}

// TestNormalizePathSeparators 反斜杠归一化与运行平台无关：
// 任意平台都应把 `\` 视为目录分隔符。
func TestNormalizePathSeparators(t *testing.T) {
	cases := map[string]string{
		`..\ofApp.h`:      "../ofApp.h",
		`sub\deep\foo.h`:  "sub/deep/foo.h",
		"already/slash.h": "already/slash.h",
		`mixed\path/to.h`: "mixed/path/to.h",
		`no_separator.h`:  "no_separator.h",
		"":                "",
	}
	for in, want := range cases {
		if got := helper.NormalizePathSeparators(in); got != want {
			t.Errorf("NormalizePathSeparators(%q) = %q, want %q", in, got, want)
		}
	}
}
