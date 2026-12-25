package pt_neg

import "errors"

type inner struct{ id string }

func (i inner) Close() error                  { return nil }
func (i inner) String() string                { return i.id }
func (i inner) Error() string                 { return i.id }
func (i inner) Unwrap() error                 { return nil }
func (i inner) GoString() string              { return i.id }
func (i inner) MarshalJSON() ([]byte, error)  { return nil, nil }
func (i inner) UnmarshalJSON(b []byte) error  { return nil }
func (i inner) MarshalText() ([]byte, error)  { return nil, nil }
func (i inner) UnmarshalText(b []byte) error  { return nil }
func (i inner) Fetch(id string) (string, int) { return id, 1 }
func (i inner) Two(a, b string) string        { return a + b }
func (i inner) Ping()                         {}
func (i inner) Other()                        {}

type wrapper struct{ d inner }

// Standard Go protocol methods (0-arg) MUST NOT be flagged.
func (w wrapper) Close() error                 { return w.d.Close() }
func (w wrapper) String() string               { return w.d.String() }
func (w wrapper) Error() string                { return w.d.Error() }
func (w wrapper) Unwrap() error                { return w.d.Unwrap() }
func (w wrapper) GoString() string             { return w.d.GoString() }
func (w wrapper) MarshalJSON() ([]byte, error) { return w.d.MarshalJSON() }
func (w wrapper) UnmarshalJSON(b []byte) error { return w.d.UnmarshalJSON(b) }
func (w wrapper) MarshalText() ([]byte, error) { return w.d.MarshalText() }
func (w wrapper) UnmarshalText(b []byte) error { return w.d.UnmarshalText(b) }

// 0-arg method calling a differently-named method MUST NOT be flagged.
func (w wrapper) Trigger() { w.d.Ping() }

// 0-arg method calling a helper method getter (not a field) MUST NOT be flagged.
func (w wrapper) getInner() inner { return w.d }
func (w wrapper) Other()          { w.getInner().Other() }

// 0-arg top-level function MUST NOT be flagged.
func NewDefault() error { return errors.New("x") }
func RunGlobal()        { (inner{}).Ping() }

// Field getter MUST NOT be flagged.
func (w wrapper) ID() string { return w.d.id }

// Type conversion and builtins MUST NOT be flagged.
type UserID string

func ToUserID(s string) UserID { return UserID(s) }
func ToLen(s string) int       { return len(s) }
func CloseCh(ch chan int)      { close(ch) }
func PanicMsg(s string)        { panic(s) }

// Parameter transformation, extra arg, missing arg, reordered arg MUST NOT be flagged.
func (w wrapper) FetchNorm(id string) (string, int) { return w.d.Fetch(id + "!") }
func (w wrapper) Swap(a, b string) string           { return w.d.Two(b, a) }
func (w wrapper) Extra(a string) string             { return w.d.Two(a, "default") }
func (w wrapper) Drop(a, b string) (string, int)    { return w.d.Fetch(a) }
func (w wrapper) Blank(_ string) (string, int)      { return w.d.Fetch("fixed") }

// Guard / defer / multi-statement MUST NOT be flagged.
func (w wrapper) Guarded(id string) (string, int) {
	if id == "" {
		return "", 0
	}
	return w.d.Fetch(id)
}

// Closure literal callee MUST NOT be flagged.
func CallLit(id string) string { return func(s string) string { return s }(id) }
