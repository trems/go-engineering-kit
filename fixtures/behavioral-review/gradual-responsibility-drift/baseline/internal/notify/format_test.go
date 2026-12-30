package notify

import "testing"

func TestFormatNoticeSubject(t *testing.T) {
	got := FormatNoticeSubject("dunning", "inv-1")
	want := "[dunning] account update inv-1"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
