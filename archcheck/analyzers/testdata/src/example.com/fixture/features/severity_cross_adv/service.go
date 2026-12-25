package severitycrossadv

import "example.com/fixture/domain"

var _ = domain.TaskID("raw") // want `\[ARCH002\] \[advisory\] crossconv: constant conversion to domain\.TaskID manufactures a domain value without validation; call domain\.ParseTaskID\(\.\.\.\) instead`
