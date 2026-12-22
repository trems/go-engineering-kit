// Package app holds the small-cli core: flag parsing and counting.
// It stays a flat, boring package on purpose — a utility this size needs
// no layers, and the Minimal profile keeps it that way.
package app

import (
	"bufio"
	"flag"
	"fmt"
	"io"
)

// Options controls which counters are printed.
type Options struct {
	Lines bool
	Words bool
	Bytes bool
}

// Count is the result of counting one input.
type Count struct {
	Lines int
	Words int
	Bytes int
}

// ParseArgs builds Options from command-line arguments.
func ParseArgs(args []string) (Options, []string, error) {
	opts := Options{}
	fs := flag.NewFlagSet("cli", flag.ContinueOnError)
	fs.BoolVar(&opts.Lines, "lines", false, "count lines")
	fs.BoolVar(&opts.Words, "words", false, "count words")
	fs.BoolVar(&opts.Bytes, "bytes", false, "count bytes")
	if err := fs.Parse(args); err != nil {
		return Options{}, nil, err
	}
	if !opts.Lines && !opts.Words && !opts.Bytes {
		opts.Lines, opts.Words, opts.Bytes = true, true, true
	}
	return opts, fs.Args(), nil
}

// CountReader counts lines, words and bytes of r. Bytes are counted from
// what is actually read (no phantom trailing newline; CRLF stays 2 bytes).
func CountReader(r io.Reader) (Count, error) {
	var c Count
	cr := &countingReader{r: r}
	sc := bufio.NewScanner(cr)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	inWord := false
	for sc.Scan() {
		line := sc.Bytes()
		c.Lines++
		inWord = false
		for _, b := range line {
			isSpace := b == ' ' || b == '\t'
			if !isSpace && !inWord {
				c.Words++
			}
			inWord = !isSpace
		}
	}
	if err := sc.Err(); err != nil {
		return Count{}, err
	}
	c.Bytes = int(cr.n)
	return c, nil
}

// countingReader totals every byte pulled through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Run parses args, counts every input (stdin when none), and prints one
// summary line per input.
func Run(args []string, stdin io.Reader, stdout io.Writer) error {
	opts, files, err := ParseArgs(args)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		c, err := CountReader(stdin)
		if err != nil {
			return err
		}
		return printCount(stdout, c, "", opts)
	}
	for _, name := range files {
		c, err := countFile(name)
		if err != nil {
			return err
		}
		if err := printCount(stdout, c, name, opts); err != nil {
			return err
		}
	}
	return nil
}

func countFile(name string) (Count, error) {
	f, err := openFile(name)
	if err != nil {
		return Count{}, err
	}
	defer func() { _ = f.Close() }()
	return CountReader(f)
}

func printCount(w io.Writer, c Count, name string, opts Options) error {
	out := ""
	add := func(on bool, format string, arg int) {
		if on {
			if out != "" {
				out += " "
			}
			out += fmt.Sprintf(format, arg)
		}
	}
	add(opts.Lines, "%d lines", c.Lines)
	add(opts.Words, "%d words", c.Words)
	add(opts.Bytes, "%d bytes", c.Bytes)
	if name != "" {
		out += " " + name
	}
	_, err := fmt.Fprintln(w, out)
	return err
}
