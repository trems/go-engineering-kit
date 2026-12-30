package metrics

type Collector struct {
	runs map[string]int
}

func NewCollector() *Collector {
	return &Collector{runs: map[string]int{}}
}

func (c *Collector) IncJobRun(name string) {
	c.runs[name]++
}

func (c *Collector) Count(name string) int {
	return c.runs[name]
}
