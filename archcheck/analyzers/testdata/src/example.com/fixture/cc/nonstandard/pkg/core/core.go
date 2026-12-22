package core

type ID string

func ParseID(s string) (ID, error) { return ID(s), nil }

func samePackageConversions(s string, id ID) []any {
	return []any{ID(s), ID("const"), string(id), ID(3), ID(id)}
}
