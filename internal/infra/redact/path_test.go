package redact

import "testing"

func TestAnonymizeHomeDirPOSIXAndBoundary(t *testing.T) {
	home := "/home/alice"
	in := `cwd=/home/alice/work/repo file:///home/alice/.plume-mygo/logs/plume.log sibling=/home/alice2/app suffix=foo/home/alice`
	got := AnonymizeHomeDir(in, home)
	want := `cwd=<HOME>/work/repo file://<HOME>/.plume-mygo/logs/plume.log sibling=/home/alice2/app suffix=foo/home/alice`
	if got != want {
		t.Fatalf("POSIX home anonymize mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestAnonymizeHomeDirWindowsVariants(t *testing.T) {
	home := `D:\profiles\alice`
	in := `raw=d:\profiles\alice\repo slash=D:/profiles/alice/doc json="D:\\profiles\\alice\\logs\\plume.log" other=D:\profiles\alice2\x`
	got := AnonymizeHomeDir(in, home)
	want := `raw=<HOME>\repo slash=<HOME>/doc json="<HOME>\\logs\\plume.log" other=D:\profiles\alice2\x`
	if got != want {
		t.Fatalf("Windows home anonymize mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestAnonymizeHomeDirRejectsUnsafePrefixes(t *testing.T) {
	for _, badHome := range []string{"", "/", `\`, `D:\`, `D:/`, "ab"} {
		in := "path=/a/b/c"
		if got := AnonymizeHomeDir(in, badHome); got != in {
			t.Fatalf("unsafe home %q must not modify text: got=%q", badHome, got)
		}
	}
}

func TestTextWithHomeCombinesSecretAndPathRedaction(t *testing.T) {
	home := "/home/alice"
	in := "open /home/alice/.env failed: Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123def456"
	got := TextWithHome(in, home)
	want := "open <HOME>/.env failed: Authorization: Bearer [secret]"
	if got != want {
		t.Fatalf("TextWithHome mismatch:\n got: %s\nwant: %s", got, want)
	}
}
