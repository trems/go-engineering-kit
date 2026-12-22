package excluded

import (
	_ "net/http"

	"example.com/fixture/domain"
)

type ExcludedModel struct {
	Name string
}

func NewExcludedModel() *ExcludedModel { return &ExcludedModel{} }

var _ = domain.Task{}

var _ = domain.TaskID("excluded")
