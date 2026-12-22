package analyzers

import (
	"go/ast"
	"testing"
)

func TestDTOMarkerReasonOnlyAtCommentLineStart(t *testing.T) {
	group := func(comments ...string) *ast.CommentGroup {
		list := make([]*ast.Comment, len(comments))
		for i, text := range comments {
			list[i] = &ast.Comment{Text: text}
		}
		return &ast.CommentGroup{List: list}
	}
	cases := []struct {
		name       string
		doc        *ast.CommentGroup
		wantFound  bool
		wantReason string
	}{
		{
			name:      "prose mention does not match",
			doc:       group("// Unlike archcheck:dto elsewhere, this model is validated."),
			wantFound: false,
		},
		{
			name:      "prose mention in block comment does not match",
			doc:       group("/* This text mentions archcheck:dto in prose. */"),
			wantFound: false,
		},
		{
			name:       "marker at line start with reason",
			doc:        group("// archcheck:dto wire response projection"),
			wantFound:  true,
			wantReason: "wire response projection",
		},
		{
			name:      "marker at line start without space is still a marker",
			doc:       group("//archcheck:dto"),
			wantFound: true,
		},
		{
			name:      "bare marker has empty reason",
			doc:       group("//   archcheck:dto"),
			wantFound: true,
		},
		{
			name:       "marker on later line after prose",
			doc:        group("// field model", "// archcheck:dto stable payload"),
			wantFound:  true,
			wantReason: "stable payload",
		},
		{
			name:       "block comment line start",
			doc:        group("/*\n * archcheck:dto wire format\n */"),
			wantFound:  true,
			wantReason: "wire format",
		},
		{
			name:      "marker prefix of another word does not match",
			doc:       group("// archcheck:dtoX is not the marker"),
			wantFound: false,
		},
		{
			name:      "nil doc",
			doc:       nil,
			wantFound: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			found, reason := dtoMarkerReason(tc.doc, "archcheck:dto")
			if found != tc.wantFound || reason != tc.wantReason {
				t.Fatalf("dtoMarkerReason = (%v, %q), want (%v, %q)", found, reason, tc.wantFound, tc.wantReason)
			}
		})
	}
}
