package main

import (
	"errors"
	"fmt"
	"strings"
)

const selectorPrompt = `# Selector prompt

Read only the package inventory above. For each package, contrast the narrowest plausible role supported by how other packages use its API with the distinct decisions suggested by its internal methods, calls and field writes. Check callers, sibling packages and test names for alternative explanations, and include quiet packages. Do not infer a defect or ownership from names, size, fan-out or equal constants alone. Report the package inventory, then choose at most two packages with the strongest specific discrepancy between what other packages expect of them and the responsibilities they implement, for independent inspection; zero findings or choices are allowed. No diagnosis or repairs.

End with exactly one final line:
SHORTLIST: <package-id>
or
SHORTLIST: <package-id>, <package-id>
or
SHORTLIST: none

Before sending, check every selected ID: copy only the first token after "## " from its inventory heading, keeping the full %s: prefix on each ID and omitting the package path. Do not drop the prefix or append paths. Example from another inventory (not valid here): SHORTLIST: a4b0d53e8c19:p901, a4b0d53e8c19:p902
Use at most two distinct IDs from this inventory; only one SHORTLIST line is allowed, and it must be the final non-empty line.
`

const reviewTask = `Perform an independent offline modularity review of package %[1]s using gek-modularity. Read the real Go sources of %[1]s and its relevant callers and tests. Map responsibilities, actual decisions, state changes, shared knowledge and independent reasons to change. Verify calls against the code, weigh counterevidence, allow zero findings, and report only prioritized findings with symbols, change scenario, coordination cost, confidence, counterargument and the smallest behavior-preserving repair with tests. Treat this instruction as a review target, not evidence of a defect.`

func joinOrNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func writeDecls(out *strings.Builder, title string, decls []declarationRecord) {
	fmt.Fprintf(out, "%s:\n", title)
	if len(decls) == 0 {
		out.WriteString("  none\n")
		return
	}
	for _, decl := range decls {
		fmt.Fprintf(out, "  %s [%s]\n", decl.Name, decl.File)
		fmt.Fprintf(out, "    calls: %s\n", joinOrNone(decl.Calls))
		fmt.Fprintf(out, "    writes: %s\n", joinOrNone(decl.Writes))
		if len(decl.Returns) > 0 {
			fmt.Fprintf(out, "    returns fields: %s\n", strings.Join(decl.Returns, ", "))
		}
	}
}

func (inv *inventory) coverageLine() string {
	var out strings.Builder
	out.WriteString("coverage: parsed regular Go files, including tests and quiet packages")
	if inv.includeGenerated {
		out.WriteString(" and generated files")
	} else {
		out.WriteString("; skipped generated files")
	}
	out.WriteString("; skipped symlinks, vendor, testdata, hidden/underscore directories, nested modules and non-regular files")
	if inv.excludeCount > 0 {
		if inv.excludeCount == 1 {
			out.WriteString("; applied 1 exclude pattern")
		} else {
			fmt.Fprintf(&out, "; applied %d exclude patterns", inv.excludeCount)
		}
	}
	out.WriteString("; build tags not evaluated; read/parse failures abort.\n")
	return out.String()
}

func (inv *inventory) limitsLine() string {
	var out strings.Builder
	out.WriteString("limits: syntactic AST outline only; no source bodies, comments, literal values, type resolution, dataflow or runtime order; imports are local module-relative paths; calls and writes are per function/method with relative source file (tests end _test.go); package-level initializers omitted")
	if inv.returnFields {
		out.WriteString("; returns fields are keyed composite literal names directly in return statements, sorted and deduped; explicit map/slice/array literals are omitted and named map/array aliases are syntactically indistinguishable from structs")
	}
	out.WriteString(".\n\n")
	return out.String()
}

func (inv *inventory) outline() string {
	var out strings.Builder
	fmt.Fprintf(&out, "PACKAGE INVENTORY digest=%s\n", inv.Digest)
	out.WriteString(inv.coverageLine())
	out.WriteString(inv.limitsLine())
	for _, pkg := range inv.Packages {
		fmt.Fprintf(&out, "## %s %s\n", pkg.ID, pkg.Path)
		fmt.Fprintf(&out, "imports: %s\n", joinOrNone(pkg.Imports))
		writeDecls(&out, "functions", pkg.Functions)
		writeDecls(&out, "methods", pkg.Methods)
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, selectorPrompt, inv.Digest[:digestPrefixLen])
	return out.String()
}

func (inv *inventory) pathByID() map[string]string {
	paths := make(map[string]string, len(inv.Packages))
	for _, pkg := range inv.Packages {
		paths[pkg.ID] = pkg.Path
	}
	return paths
}

func (inv *inventory) validateSelection(response string) ([]string, error) {
	lines := strings.Split(response, "\n")
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if trimmed := strings.TrimSpace(lines[i]); trimmed != "" {
			last = trimmed
			break
		}
	}
	shortlistCount := 0
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "SHORTLIST:") {
			shortlistCount++
		}
	}
	if shortlistCount > 1 {
		return nil, errors.New("multiple SHORTLIST lines")
	}
	if last == "" {
		return nil, errors.New("missing final SHORTLIST line")
	}
	if !strings.HasPrefix(last, "SHORTLIST:") {
		return nil, errors.New("final line must be a SHORTLIST line")
	}
	payload := strings.TrimSpace(strings.TrimPrefix(last, "SHORTLIST:"))
	if payload == "none" {
		return []string{}, nil
	}
	parts := strings.Split(payload, ",")
	if len(parts) > 2 {
		return nil, errors.New("SHORTLIST must contain none or one to two package IDs")
	}
	paths := inv.pathByID()
	seen := map[string]struct{}{}
	selected := make([]string, 0, len(parts))
	for _, raw := range parts {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, errors.New("empty package ID in SHORTLIST")
		}
		if id == "none" {
			return nil, errors.New("none cannot be combined with package IDs")
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, fmt.Errorf("duplicate package ID %q", id)
		}
		path, known := paths[id]
		if !known {
			return nil, fmt.Errorf("unknown or stale package ID %q", id)
		}
		seen[id] = struct{}{}
		selected = append(selected, path)
	}
	return selected, nil
}

func reviewTasks(paths []string) []string {
	tasks := make([]string, 0, len(paths))
	for _, path := range paths {
		tasks = append(tasks, fmt.Sprintf(reviewTask, path))
	}
	return tasks
}
