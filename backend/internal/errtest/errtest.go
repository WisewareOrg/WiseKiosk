// Package errtest holds what test plumbing does with the error of a call that cannot fail on the values
// the plumbing writes, or whose failure the caller judges by the rest of the result.
package errtest

// Must is value, or a panic where err is not nil: the plumbing wrote the input, so a failure is a
// defect in the plumbing and not a case a test reads.
func Must[T any](value T, err error) T {
	Check(err)
	return value
}

// Check panics where err is not nil, as Must does.
func Check(err error) {
	if err != nil {
		panic(err)
	}
}

// Ignore takes the results of a call that the caller judges by whether it returned and not by what it
// returned, so a fuzz target that asks only that an input is neither a hang nor a panic spells the
// error it discards.
func Ignore(...any) {}
