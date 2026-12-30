package reports

import "math"

// Axis is the scale of a chart. It is worked out here, so that the page and the PDF have the
// same one.
type Axis struct {
	Lowest  float64   `json:"lowest"`
	Highest float64   `json:"highest"`
	Steps   []float64 `json:"steps"`
}

// mostSteps is how many parts an axis has at most.
const mostSteps = 5

// axisOf is an axis that holds the values, in round steps. fromZero is for bars, whose length
// means something only from zero.
func axisOf(fromZero bool, values ...float64) *Axis {
	lowest, highest := math.Inf(1), math.Inf(-1)
	for _, value := range values {
		lowest, highest = min(lowest, value), max(highest, value)
	}
	if len(values) == 0 {
		lowest, highest = 0, 0
	}
	if fromZero {
		lowest, highest = min(lowest, 0), max(highest, 0)
	}
	if lowest == highest {
		// A value that never changed still has room above and below it.
		if fromZero {
			highest = lowest + 1
		} else {
			lowest, highest = lowest-1, highest+1
		}
	}
	return steps(lowest, highest, roundStep((highest-lowest)/mostSteps))
}

// roundStep is the next of 1, 2, 2.5 and 5 times a power of ten.
func roundStep(least float64) float64 {
	power := math.Pow(10, math.Floor(math.Log10(least)))
	for _, factor := range []float64{1, 2, 2.5, 5, 10} {
		// What dividing leaves behind must not push it a step further.
		if step := factor * power; step >= least*(1-1e-9) {
			return step
		}
	}

	return 10 * power
}

func steps(lowest, highest, step float64) *Axis {
	first, last := math.Floor(lowest/step+1e-9), math.Ceil(highest/step-1e-9)
	axis := &Axis{Steps: []float64{}}
	for at := first; at <= last; at++ {
		// Rounded, or 3 times 0.1 is not 0.3.
		value := cleaned(at * step)
		axis.Steps = append(axis.Steps, value)
	}
	axis.Lowest, axis.Highest = axis.Steps[0], axis.Steps[len(axis.Steps)-1]

	return axis
}

// cleaned drops what adding floating-point numbers leaves in the last digits.
func cleaned(value float64) float64 {
	if value == 0 {
		return 0
	}
	power := math.Pow10(11 - int(math.Floor(math.Log10(math.Abs(value)))))
	return math.Round(value*power) / power

}

// hours are the steps of an axis of time, in seconds: people read 6 h and 12 h, not 5 h and 10 h.
var hours = []float64{1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 2 * 3600, 3 * 3600, 6 * 3600, 12 * 3600,
	86400, 2 * 86400, 5 * 86400, 10 * 86400, 20 * 86400, 50 * 86400, 100 * 86400, 200 * 86400, 500 * 86400}

// timeAxisOf is the axis of times in seconds, from zero.
func timeAxisOf(longest float64) *Axis {
	for _, step := range hours {
		if longest <= step*mostSteps {
			return steps(0, max(longest, step), step)
		}
	}

	return steps(0, longest, roundStep(longest/mostSteps))
}
