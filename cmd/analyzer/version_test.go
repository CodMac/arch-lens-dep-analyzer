package main

import "testing"

// TestVersionStringDefault 验证源码构建下 versionString 采用默认构建信息。
func TestVersionStringDefault(t *testing.T) {
	// 保存并恢复包级构建变量，避免与其他用例相互污染。
	oldVersion, oldCommit, oldDate := version, commit, date
	t.Cleanup(func() {
		version, commit, date = oldVersion, oldCommit, oldDate
	})

	version, commit, date = "dev", "none", "unknown"

	got := versionString()
	want := "arch-lens-dep-analyzer dev (commit none, built unknown)"
	if got != want {
		t.Fatalf("versionString() = %q, want %q", got, want)
	}
}

// TestVersionStringInjected 验证发布流水线通过 -ldflags 注入构建信息后的输出。
func TestVersionStringInjected(t *testing.T) {
	oldVersion, oldCommit, oldDate := version, commit, date
	t.Cleanup(func() {
		version, commit, date = oldVersion, oldCommit, oldDate
	})

	version, commit, date = "v0.1.0", "abc1234", "2026-12-16T00:00:00Z"

	got := versionString()
	want := "arch-lens-dep-analyzer v0.1.0 (commit abc1234, built 2026-12-16T00:00:00Z)"
	if got != want {
		t.Fatalf("versionString() = %q, want %q", got, want)
	}
}
