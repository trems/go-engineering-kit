package domain

type Thing struct {
	Name string // want `\[ARCH003\] \[audit\] domainfields: exported field domain\.Thing\.Name on constructor-backed type domain\.Thing lets callers bypass validation in domain\.NewThing; make the field unexported and expose an accessor, or mark the type // archcheck:dto <reason>`
}

func NewThing() *Thing { return &Thing{} }
