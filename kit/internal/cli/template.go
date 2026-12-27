package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"

	kitassets "github.com/trems/go-engineering-kit"
)

func errorsIsHelp(err error) bool {
	return errors.Is(err, flag.ErrHelp)
}

// listTemplates returns all embedded template and profile asset names in
// deterministic order.
func listTemplates() ([]string, error) {
	var names []string
	for _, root := range []string{"templates", "profiles"} {
		err := fs.WalkDir(kitassets.Assets, root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasPrefix(p, "templates/") {
				names = append(names, strings.TrimPrefix(p, "templates/"))
			} else if strings.HasSuffix(p, "/.golangci.yml") || strings.HasSuffix(p, "/archcheck.yaml") {
				names = append(names, p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(names)
	return names, nil
}

// runTemplate writes a verbatim embedded template or profile config to stdout
// (or lists available names with --list / no argument). Read-only: never
// touches the filesystem or requires a kit source checkout.
func runTemplate(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("template", stderr, "template [--list | <name>]")
	var list bool
	fs.BoolVar(&list, "list", false, "list available embedded template and profile asset names")
	if err := fs.Parse(args); err != nil {
		if errorsIsHelp(err) {
			return 0
		}
		return 2
	}
	if list || fs.NArg() == 0 {
		if fs.NArg() > 0 {
			fmt.Fprintln(stderr, "gek: --list does not take a template name")
			return 2
		}
		names, err := listTemplates()
		if err != nil {
			return emit("", 2, err, stdout, stderr)
		}
		for _, n := range names {
			fmt.Fprintln(stdout, n)
		}
		return 0
	}
	if fs.NArg() > 1 {
		fmt.Fprintf(stderr, "gek: unexpected argument %q (want a single template name)\n", fs.Arg(1))
		return 2
	}
	name := fs.Arg(0)
	data, err := readTemplateAsset(name)
	if err != nil {
		return emit("", 2, err, stdout, stderr)
	}
	if _, err := stdout.Write(data); err != nil {
		fmt.Fprintf(stderr, "gek: write template: %v\n", err)
		return 2
	}
	return 0
}

func readTemplateAsset(name string) ([]byte, error) {
	if strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
		return nil, fmt.Errorf("invalid template name %q", name)
	}
	switch name {
	case "minimal", "standard", "strict":
		return kitassets.ProfileConfig(name)
	}
	if strings.HasPrefix(name, "profiles/") {
		return fs.ReadFile(kitassets.Assets, name)
	}
	return kitassets.Template(name)
}
