package domain

// Task is a domain entity with a pointer constructor and unexported field.
type Task struct {
	id string
}

func NewTask(id string) (*Task, error) { return &Task{id: id}, nil }

// Item has a value constructor.
type Item struct {
	label string
}

func NewItem(label string) (Item, error) { return Item{label: label}, nil }

// Box is generic with a pointer constructor.
type Box[T any] struct {
	value T
}

func NewBox[T any](v T) *Box[T] { return &Box[T]{value: v} }

// Token uses the Parse prefix constructor.
type Token struct {
	raw string
}

func ParseToken(s string) (Token, error) { return Token{raw: s}, nil }

// NoCtor has no constructor.
type NoCtor struct{ X int }

// Fake has a constructor name that does not return Fake.
type Fake struct{ X int }

func NewFake() string { return "" }

// Ignored is excluded through ctorbypass.ignore_types.
type Ignored struct{ x int }

func NewIgnored() *Ignored { return &Ignored{} }

// MustThing uses a custom constructor prefix in prefixes.yaml.
type MustThing struct {
	v string
}

func MustMustThing(v string) *MustThing { return &MustThing{v: v} }

// TaskAlias aliases Task.
type TaskAlias = Task

// Payload has exported fields and a documented DTO marker, plus a pointer
// receiver method to ensure pointer receivers do not affect constructor lookup.
//
// archcheck:dto fixture payload with exported fields
type Payload struct {
	Name string
}

func NewPayload(name string) (*Payload, error) { return &Payload{Name: name}, nil }

func (p *Payload) Valid() bool { return p != nil && p.Name != "" }

// Basic named types used by crossconv tests.
type TaskID string

type SessionID string

type Quantity int

type IgnoredID string

type RawAlias = TaskID

func ParseTaskID(s string) (TaskID, error) { return TaskID(s), nil }

// Conversions inside the declaring package are approved helpers.
func (id TaskID) StringRaw() string      { return string(id) }
func TaskIDFromInt(n int) TaskID         { return TaskID(n) }
func TaskIDFromOther(o SessionID) TaskID { return TaskID(o) }
func TaskIDFromConst() TaskID            { return TaskID("constant") }
func (id TaskID) ToSession() SessionID   { return SessionID(id) }
func (q Quantity) Raw() int              { return int(q) }
func taskIDLiteral() TaskID              { return TaskID(3) }
func ignoredConversion() IgnoredID       { return IgnoredID("x") }
func bytesToString(b []byte) string      { return string(b) }
