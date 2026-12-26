package scan

import "testing"

func TestSkipQuotedNewlinePolicy(t *testing.T) {
	src := []byte(`"ab` + "\n" + `cd"`)
	// 不因换行截断：跳过整个字面量到右引号之后。
	if got, want := SkipQuoted(src, 0, '"', false), len(src); got != want {
		t.Fatalf("stopAtNewline=false got %d, want %d", got, want)
	}
	// 因换行截断：返回换行下标。
	want := len([]byte(`"ab`))
	if got := SkipQuoted(src, 0, '"', true); got != want {
		t.Fatalf("stopAtNewline=true got %d, want %d", got, want)
	}
}

func TestSkipQuotedTerminated(t *testing.T) {
	src := []byte(`"abc" rest`)
	if got, want := SkipQuoted(src, 0, '"', true), 5; got != want {
		t.Fatalf("got %d, want %d", got, want)
	}
}

func TestLineEndIncludeNewline(t *testing.T) {
	src := []byte("abc\ndef")
	if got, want := LineEnd(src, 0, false), 3; got != want {
		t.Fatalf("exclude newline got %d, want %d", got, want)
	}
	if got, want := LineEnd(src, 0, true), 4; got != want {
		t.Fatalf("include newline got %d, want %d", got, want)
	}
	// 无换行时两者都返回 len。
	if got, want := LineEnd(src, 4, true), len(src); got != want {
		t.Fatalf("no newline got %d, want %d", got, want)
	}
}

func TestIsIdentChar(t *testing.T) {
	for _, c := range []byte("aZ_09") {
		if !IsIdentChar(c) {
			t.Errorf("%q should be ident char", c)
		}
	}
	for _, c := range []byte("-$ .") {
		if IsIdentChar(c) {
			t.Errorf("%q should not be ident char", c)
		}
	}
}
