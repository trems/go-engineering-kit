package adopt

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"gopkg.in/yaml.v3"
)

// DiscoveredConfig is one proposed per-module archcheck.yaml: the
// target-relative destination and the complete tailored YAML content.
type DiscoveredConfig struct {
	Destination string `json:"destination"`
	Content     string `json:"content"`
}

// Discovery matches complete directory segments only, never substrings
// ("pkg/core" qualifies, "score" does not); see classifySegments for the
// container/refinement rules.
func ioImports() []string { return []string{"database/sql", "net/http", "os/exec"} }

// discoverArchcheckItems walks the target's modules and builds one tailored,
// validated archcheck.yaml per discovered module root (no root config for a
// container-only target). It never writes to disk.
func discoverArchcheckItems(absTarget string) (items []PlanItem, discovered []DiscoveredConfig, warnings []string, err error) {
	mods, err := modules.Discover(absTarget)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, m := range mods {
		relDest := "archcheck.yaml"
		altDest := ".archcheck.yaml"
		if m.RelDir != "." {
			relDest = m.RelDir + "/archcheck.yaml"
			altDest = m.RelDir + "/.archcheck.yaml"
		}
		content, warn, genErr := generateModuleConfig(m)
		if genErr != nil {
			return nil, nil, nil, genErr
		}
		if warn != "" {
			warnings = append(warnings, warn)
		}
		items = append(items, PlanItem{
			Dest:    relDest,
			Alt:     altDest,
			Content: content,
		})
		discovered = append(discovered, DiscoveredConfig{Destination: relDest, Content: string(content)})
	}
	return items, discovered, warnings, nil
}

// generateModuleConfig tailors the embedded strict config to the module's
// discovered package directories. Every generated document is validated with
// the shared public validator before it can be previewed or applied.
func generateModuleConfig(m modules.Module) ([]byte, string, error) {
	strict, err := kitassets.StrictArchcheckConfig()
	if err != nil {
		return nil, "", err
	}
	roots, err := discoverRoots(m)
	if err != nil {
		return nil, "", err
	}
	var protected []string
	var boundaries []boundary
	if len(roots["domain"]) == 0 {
		protected = []string{}
		boundaries = []boundary{}
	} else {
		protected = roots["domain"]
		deny := append([]string{}, ioImports()...)
		for _, cat := range []string{"service", "outer", "transport", "entry"} {
			deny = append(deny, roots[cat]...)
		}
		deny = sortedUnique(deny)
		// Deny roots that prefix-match the domain's own tree (e.g. a service
		// root enclosing internal/app/domain) stay denied; allow_imports
		// narrowly re-permits exactly the domain root and its descendants.
		boundaries = append(boundaries, boundary{
			Name:   "domain-no-infra",
			From:   roots["domain"],
			Denies: deny,
			Allows: roots["domain"],
			Reason: "inferred domain packages must stay independent of service/outer layers, entry points and I/O (heuristic — review the inferred roots)",
		})
		if len(roots["service"]) > 0 && len(roots["transport"])+len(roots["entry"]) > 0 {
			deny := append([]string{}, "net/http")
			deny = append(deny, roots["transport"]...)
			deny = append(deny, roots["entry"]...)
			// An enclosing service root (e.g. internal/app around
			// internal/app/http or internal/app/repo) would via prefix
			// semantics subject the nested transport/outer/domain packages to
			// this boundary; allow_imports cannot fix that importer-side
			// overbreadth, so drop such roots.
			from := dropRoleAncestors(roots["service"], append(append(append(append([]string{}, roots["transport"]...), roots["entry"]...), roots["outer"]...), roots["domain"]...))
			if len(from) > 0 {
				boundaries = append(boundaries, boundary{
					Name:   "service-no-transport",
					From:   from,
					Denies: sortedUnique(deny),
					Reason: "inferred service packages must not import transport/entry-point packages or net/http directly (heuristic — review the inferred roots)",
				})
			}
		}
	}
	doc, err := renderDiscovered(strict, protected, boundaries)
	if err != nil {
		return nil, "", err
	}
	if err := archcheck.ValidateConfig(doc); err != nil {
		return nil, "", fmt.Errorf("generated config for module %s is invalid: %w", m.RelDir, err)
	}
	warn := ""
	if len(protected) == 0 {
		warn = fmt.Sprintf("module %s: no domain boundary inferred from its package directories — manual archcheck configuration required", m.RelDir)
	}
	return doc, warn, nil
}

type boundary struct {
	Name   string
	From   []string
	Denies []string
	Allows []string
	Reason string
}

// discoverRoots maps the module's package directories (directories with Go
// source) to domain/service/transport/outer/entry import-path roots by their
// complete path segments. Nested modules, skipped directories and symlinked
// directories are never attributed to this module.
func discoverRoots(m modules.Module) (map[string][]string, error) {
	pkgDirs := map[string]bool{}
	err := filepath.WalkDir(m.AbsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			if strings.HasSuffix(d.Name(), ".go") {
				rel, relErr := filepath.Rel(m.AbsDir, filepath.Dir(path))
				if relErr != nil {
					return relErr
				}
				pkgDirs[filepath.ToSlash(rel)] = true
			}
			return nil
		}
		if path == m.AbsDir {
			return nil
		}
		if modules.IsSkipDir(d.Name()) || d.Type()&fs.ModeSymlink != 0 {
			return filepath.SkipDir
		}
		// Any nested go.mod entry (including a broken/symlinked one) marks a
		// subtree owned by another module — never attribute it to this one.
		// A stat error other than "absent" fails the whole discovery.
		if _, statErr := os.Lstat(filepath.Join(path, "go.mod")); statErr == nil {
			return filepath.SkipDir
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	roots := map[string][]string{}
	for rel := range pkgDirs {
		cat, rootRel := classifySegments(rel)
		if cat == "" {
			continue
		}
		imp := m.ModulePath
		if rootRel != "." {
			imp = m.ModulePath + "/" + rootRel
		}
		roots[cat] = append(roots[cat], imp)
	}
	for cat, list := range roots {
		roots[cat] = sortedUnique(list)
	}
	return roots, nil
}

// dropRoleAncestors removes roots that would also match a protected role's
// own package tree (equal to or an ancestor of any role root).
func dropRoleAncestors(roots, roles []string) []string {
	var out []string
	for _, r := range roots {
		covered := false
		for _, role := range roles {
			if r == role || strings.HasPrefix(role, r+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, r)
		}
	}
	return out
}

// classifySegments classifies a package directory by complete path segments
// and reports the category plus the root directory. Left-to-right scan: the
// first layer segment selects the root (cmd/app -> entry cmd, storage/model
// -> outer storage, domain/http -> domain internal/domain). An enclosing
// service segment (app/usecase/service) is a container: the first subsequent
// non-service layer selects the root (internal/app/http/model -> transport
// internal/app/http), and nested names under that layer never re-root;
// explicit nested service segments refine the service root instead
// (internal/app/service -> service internal/app/service).
func classifySegments(rel string) (string, string) {
	segs := strings.Split(rel, "/")
	for i, seg := range segs {
		cat := segmentCategory(seg)
		if cat == "" {
			continue
		}
		if cat != "service" {
			return cat, strings.Join(segs[:i+1], "/")
		}
		// Service container: refine to the first deeper layer, or to the
		// deepest nested explicit service segment.
		for j := i + 1; j < len(segs); j++ {
			inner := segmentCategory(segs[j])
			if inner != "" {
				return inner, strings.Join(segs[:j+1], "/")
			}
		}
		return "service", strings.Join(segs[:i+1], "/")
	}
	return "", ""
}

// segmentCategory maps one complete path segment to its discovery role.
func segmentCategory(seg string) string {
	switch seg {
	case "domain", "model", "core":
		return "domain"
	case "service", "usecase", "app":
		return "service"
	case "transport", "http", "grpc":
		return "transport"
	case "adapter", "adapters", "storage", "repo", "infra":
		return "outer"
	case "cmd", "cli":
		return "entry"
	}
	return ""
}

func sortedUnique(list []string) []string {
	sort.Strings(list)
	out := list[:0]
	var prev string
	for i, s := range list {
		if i > 0 && s == prev {
			continue
		}
		out = append(out, s)
		prev = s
	}
	return out
}

// renderDiscovered rewrites protected_packages and boundaries in the strict
// document via yaml.Node so every other strict default is preserved verbatim.
func renderDiscovered(strict []byte, protected []string, boundaries []boundary) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(strict, &doc); err != nil {
		return nil, err
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i]
		switch key.Value {
		case "version":
			key.HeadComment = "# Generated by `gek init --discover` from the package directories found in this module.\n# This is a reviewable heuristic, not proof of a dependency direction: review every inferred root below and adjust before relying on it."
		case "protected_packages":
			if len(protected) == 0 {
				key.HeadComment = "# No domain root was inferred — configure protected_packages manually (do not fabricate coverage)."
			} else {
				key.HeadComment = "# Inferred domain roots (review: heuristics may guess wrong)."
			}
			root.Content[i+1] = strSeq(protected)
		case "boundaries":
			if len(boundaries) == 0 {
				key.HeadComment = "# No boundary was inferred — configure boundaries manually."
			} else {
				key.HeadComment = "# Inferred boundaries (review: heuristics may guess wrong)."
			}
			root.Content[i+1] = boundarySeq(boundaries)
		case "crossconv":
			key.HeadComment = "# Keep allow_to_basic false; the brownfield escape hatch is a manual, reviewed config edit — never enable it by discovery."
		}
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func strNode(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func strSeq(items []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, s := range items {
		n.Content = append(n.Content, strNode(s))
	}
	return n
}

func boundarySeq(bs []boundary) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, b := range bs {
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		pair := func(key string, val *yaml.Node) {
			m.Content = append(m.Content, strNode(key), val)
		}
		pair("name", strNode(b.Name))
		pair("from", strSeq(b.From))
		pair("deny_imports", strSeq(b.Denies))
		pair("allow_imports", strSeq(b.Allows))
		pair("reason", strNode(b.Reason))
		n.Content = append(n.Content, m)
	}
	return n
}
