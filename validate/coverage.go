package validate

// ConditionCoverage is how many of the conditions of PS3.3 the checker
// evaluates, of how many there are, counted over the tables generated:
// each Type 1C and 2C row of an attribute table once, each Conditional row
// of an IOD module table, and each Conditional row of a Functional Group
// Macros table. A condition is evaluated when it is read as data (a
// Condition), by the generator or by validate/conditions_manual.go; the rest
// are reported as not checked.
//
// The ...RecordedOnlyHere counts are the part of the evaluated ones that are
// RecordedOnlyHere: about a fact the data set records only in what the
// condition is for, which is then neither required nor forbidden.
type ConditionCoverage struct {
	Attributes, AttributesEvaluated             int
	Modules, ModulesEvaluated                   int
	FunctionalGroups, FunctionalGroupsEvaluated int

	AttributesRecordedOnlyHere       int
	ModulesRecordedOnlyHere          int
	FunctionalGroupsRecordedOnlyHere int
}

// Coverage counts the conditions the checker evaluates.
func Coverage() ConditionCoverage {
	var c ConditionCoverage
	count := func(when *Condition, total, evaluated, only *int) {
		*total++
		if when != nil {
			*evaluated++
			if when.Test == RecordedOnlyHere {
				*only++
			}
		}
	}
	for _, t := range tables {
		for _, r := range t.Rows {
			if r.Include == "" && (r.Type == Type1C || r.Type == Type2C) {
				count(r.When, &c.Attributes, &c.AttributesEvaluated, &c.AttributesRecordedOnlyHere)
			}
		}
	}
	for _, iod := range iods {
		for _, m := range iod.Modules {
			if m.Usage == Conditional {
				count(m.When, &c.Modules, &c.ModulesEvaluated, &c.ModulesRecordedOnlyHere)
			}
		}
		for _, fg := range iod.FunctionalGroups {
			if fg.Usage == Conditional {
				count(fg.When, &c.FunctionalGroups, &c.FunctionalGroupsEvaluated, &c.FunctionalGroupsRecordedOnlyHere)
			}
		}
	}
	return c
}
