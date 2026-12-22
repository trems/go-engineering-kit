//go:build !ignore

package taggeddf

type TaggedModel struct {
	Name   string // want `\[ARCH003\] domainfields: exported field taggeddf\.TaggedModel\.Name on constructor-backed type taggeddf\.TaggedModel`
	hidden int
}

func NewTaggedModel() (TaggedModel, error) { return TaggedModel{}, nil }
