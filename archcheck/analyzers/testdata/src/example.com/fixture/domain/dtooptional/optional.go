package dtooptional

// archcheck:dto
type BareAllowed struct {
	Name string
}

func NewBareAllowed() (BareAllowed, error) { return BareAllowed{}, nil }
