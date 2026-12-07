package validate

// ConditionCoverage is how many of the conditions of PS3.3 the checker
// evaluates, of how many there are, counted over the tables generated:
// each Type 1C and 2C row of an attribute table once, each Conditional row
// of an IOD module table, and each Conditional row of a Functional Group
// Macros table. A condition is evaluated when it is read as data (a
// Condition); the rest are reported as not checked.
type ConditionCoverage struct {
	Attributes, AttributesEvaluated             int
	Modules, ModulesEvaluated                   int
	FunctionalGroups, FunctionalGroupsEvaluated int
}

// Coverage counts the conditions the checker evaluates.
func Coverage() ConditionCoverage {
	var c ConditionCoverage
	for _, t := range tables {
		for _, r := range t.Rows {
			if r.Include == "" && (r.Type == Type1C || r.Type == Type2C) {
				c.Attributes++
				if r.When != nil {
					c.AttributesEvaluated++
				}
			}
		}
	}
	for _, iod := range iods {
		for _, m := range iod.Modules {
			if m.Usage == Conditional {
				c.Modules++
				if m.When != nil {
					c.ModulesEvaluated++
				}
			}
		}
		for _, fg := range iod.FunctionalGroups {
			if fg.Usage == Conditional {
				c.FunctionalGroups++
				if fg.When != nil {
					c.FunctionalGroupsEvaluated++
				}
			}
		}
	}
	return c
}
