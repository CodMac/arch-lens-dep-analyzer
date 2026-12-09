package helper

import "testing"

func TestIsFunctionPointerDeclType(t *testing.T) {
	cases := []struct {
		decl string
		want bool
	}{
		{"void (*)(int)", true},
		{"void (CJSON_CDECL *)(size_t)", true},
		{"int (Svc::*)(void)", true},
		{"int (*)[4]", false},
		{"int*", false},
		{"int", false},
	}
	for _, c := range cases {
		if got := IsFunctionPointerDeclType(c.decl); got != c.want {
			t.Errorf("IsFunctionPointerDeclType(%q) = %v, want %v", c.decl, got, c.want)
		}
	}
}

func TestFunctionPointerSignature(t *testing.T) {
	cases := []struct{ decl, sig, params string }{
		{"void (*)(int)", "void(int)", "(int)"},
		{"void (CJSON_CDECL *)(void *pointer)", "void(void*)", "(void*)"},
		{"void*(CJSON_CDECL *)(size_t size)", "void*(size_t)", "(size_t)"},
		{"int (Svc::*)(const char *name, int n)", "int(const char*,int)", "(const char*,int)"},
	}
	for _, c := range cases {
		if got := FunctionPointerSignature(c.decl); got != c.sig {
			t.Errorf("FunctionPointerSignature(%q) = %q, want %q", c.decl, got, c.sig)
		}
		if got := FunctionPointerParamSig(c.decl); got != c.params {
			t.Errorf("FunctionPointerParamSig(%q) = %q, want %q", c.decl, got, c.params)
		}
	}
}
