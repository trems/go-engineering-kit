package core

type Entity struct {
	Name   string // want `\[ARCH003\] domainfields: exported field core\.Entity\.Name on constructor-backed type core\.Entity lets callers bypass validation in core\.NewEntity`
	hidden int
}

func NewEntity(name string) (*Entity, error) { return &Entity{Name: name}, nil }

type EntityAlias = Entity

type IgnoredModel struct{ Name string }

func NewIgnoredModel() *IgnoredModel { return &IgnoredModel{} }
