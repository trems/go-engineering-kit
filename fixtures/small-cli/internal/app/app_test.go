package app

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantOpts  Options
		wantFiles int
		wantErr   bool
	}{
		{name: "no flags means everything", args: nil, wantOpts: Options{Lines: true, Words: true, Bytes: true}},
		{name: "lines only", args: []string{"-lines"}, wantOpts: Options{Lines: true}},
		{name: "words+bytes", args: []string{"-words", "-bytes"}, wantOpts: Options{Words: true, Bytes: true}},
		{name: "with file", args: []string{"-lines", "a.txt", "b.txt"}, wantOpts: Options{Lines: true}, wantFiles: 2},
		{name: "unknown flag", args: []string{"-nope"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts, files, err := ParseArgs(tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if opts != tt.wantOpts {
				t.Fatalf("opts = %+v, want %+v", opts, tt.wantOpts)
			}
			if len(files) != tt.wantFiles {
				t.Fatalf("files = %v", files)
			}
		})
	}
}

func TestCountReader(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  Count
	}{
		{name: "empty", input: "", want: Count{}},
		{name: "one line", input: "hello world\n", want: Count{Lines: 1, Words: 2, Bytes: 12}},
		{name: "multiple lines", input: "a b\n c d \n\n", want: Count{Lines: 3, Words: 4, Bytes: 11}},
		{name: "no trailing newline", input: "one two", want: Count{Lines: 1, Words: 2, Bytes: 7}},
		{name: "crlf counts real bytes", input: "a\r\nb\r\n", want: Count{Lines: 2, Words: 2, Bytes: 6}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CountReader(strings.NewReader(tt.input))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRunStdin(t *testing.T) {
	var out bytes.Buffer
	err := Run([]string{"-lines", "-words"}, strings.NewReader("one two\nthree\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "2 lines 3 words\n" {
		t.Fatalf("output = %q", got)
	}
}

func TestRunMissingFile(t *testing.T) {
	var out bytes.Buffer
	err := Run([]string{"does-not-exist.txt"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("missing file must fail")
	}
	var pe *os.PathError
	if !errors.As(err, &pe) {
		t.Fatalf("want *os.PathError, got %T", err)
	}
}
