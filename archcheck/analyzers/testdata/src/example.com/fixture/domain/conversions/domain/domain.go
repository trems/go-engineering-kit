package domain

// Conversions inside the declaring package are approved helpers and must not
// be reported by crossconv.
type ID string

type OtherID string

func ParseID(s string) (ID, error) { return ID(s), nil }

func (id ID) Raw() string         { return string(id) }
func IDFromString(s string) ID    { return ID(s) }
func IDFromConst() ID             { return ID("constant") }
func IDFromOther(o OtherID) ID    { return ID(o) }
func OtherIDFromID(id ID) OtherID { return OtherID(id) }
func IDFromInt(n int) ID          { return ID(n) }
