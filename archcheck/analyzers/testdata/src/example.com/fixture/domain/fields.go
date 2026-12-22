package domain

// Order has exported fields and a pointer constructor.
type Order struct {
	Total int // want `\[ARCH003\] domainfields: exported field domain\.Order\.Total on constructor-backed type domain\.Order .*domain\.NewOrder`
	note  string
}

func NewOrder(total int) (*Order, error) { return &Order{Total: total}, nil }

// OrderAlias is an alias; fields are reported once on Order.
type OrderAlias = Order

// ReadModel is a documented DTO exception with a reason.
// archcheck:dto wire response projection
type ReadModel struct {
	Name string
}

func NewReadModel() (ReadModel, error) { return ReadModel{}, nil }

// BareDTO has a marker without a reason.
// archcheck:dto
type BareDTO struct { // want `\[ARCH003\] domainfields: type BareDTO is marked with "archcheck:dto" but has no reason; add a brief reason`
	Name string
}

func NewBareDTO() (BareDTO, error) { return BareDTO{}, nil }

// Generic is a generic constructor-backed struct.
type Generic[T any] struct {
	Value  T // want `\[ARCH003\] domainfields: exported field domain\.Generic.*\.Value on constructor-backed type domain\.Generic.*NewGeneric`
	hidden T
}

func NewGeneric[T any](v T) *Generic[T] { return &Generic[T]{Value: v} }

// PlainModel has no constructor, so exported fields are allowed.
type PlainModel struct{ Name string }

// IgnoredModel is excluded through domainfields.ignore_types.
type IgnoredModel struct{ Name string }

func NewIgnoredModel() *IgnoredModel { return &IgnoredModel{} }

// ProseModel mentions archcheck:dto only inside prose, not at the start of a
// comment line, so it must not opt out of exported-field checks.
type ProseModel struct {
	Name string // want `\[ARCH003\] domainfields: exported field domain\.ProseModel\.Name on constructor-backed type domain\.ProseModel lets callers bypass validation in domain\.NewProseModel`
}

func NewProseModel() *ProseModel { return &ProseModel{} }
