package core

type Entity struct {
	hidden int
}

func NewEntity() (*Entity, error) { return &Entity{}, nil }

func (e *Entity) Valid() bool { return e != nil }

type Ignored struct{ x int }

func NewIgnored() *Ignored { return &Ignored{} }

func samePackageLiterals() []any {
	return []any{Entity{}, &Entity{}, new(Entity), Ignored{}, new(Ignored)}
}
