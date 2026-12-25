package domain

type Thing struct {
	Name string
}

func NewThing() *Thing { return &Thing{} }
