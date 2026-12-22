package thing

type Thing struct {
	Value string
}

func NewThing(v string) *Thing { return &Thing{Value: v} }

type ID string

func ParseID(s string) (ID, error) { return ID(s), nil }
