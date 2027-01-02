package reports

import (
	"fmt"
	"math"
	"testing"
)

func valuesOf(values ...float64) []*float64 {
	all := make([]*float64, len(values))
	for i, value := range values {
		if !math.IsNaN(value) {
			all[i] = &value
		}
	}

	return all
}

func sharesFor(values ...float64) *ShownShares {
	names := make([]string, len(values))
	for i := range names {
		names[i] = fmt.Sprintf("Stenter %d", i+1)
	}

	return sharesOf(names, valuesOf(values...), "the whole")
}

func TestPercentagesAddUpToAHundred(t *testing.T) {
	for _, values := range [][]float64{{1, 1, 1}, {1, 1, 1, 1, 1, 1, 1}, {10, 20, 30, 5}, {0.001, 1000}, {3, 0, 1}, {33.35, 33.35, 33.3}, {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}} {
		shares := sharesFor(values...)
		tenths, last := 0, 0.0
		for _, part := range shares.Parts {
			tenths += int(math.Round(part.Percent * 10))
			if part.From != last {
				t.Errorf("%v: a part begins at %v, after %v", values, part.From, last)
			}
			last = part.To
		}
		if shares.Others != nil {
			tenths += int(math.Round(shares.Others.Percent * 10))
			last = shares.Others.To
			inside := 0
			for _, row := range shares.Others.Rows {
				inside += int(math.Round(row.Percent * 10))
			}
			if inside != int(math.Round(shares.Others.Percent*10)) {
				t.Errorf("%v: the others are %v and add up to %d tenths", values, shares.Others.Percent, inside)
			}
		}
		if tenths != 1000 || last != 1 {
			t.Errorf("%v: the parts are %d tenths of a percent and end at %v", values, tenths, last)
		}
	}
}

func TestTheLargestPartIsFirstAndTheLargestRemainderIsRoundedUp(t *testing.T) {
	// Of 7: 42.857…, 28.571… and 28.571…, which leave one tenth for the largest remainder, 0.71.
	shares := sharesFor(2, 3, 2)
	got := ""
	for _, part := range shares.Parts {
		got += fmt.Sprintf("%d %s, ", part.Row, part.Text)
	}
	same(t, "the parts", got, "1 42.8%, 0 28.6%, 2 28.6%, ")
}

func TestTheSmallestBeyondEightAreOthers(t *testing.T) {
	shares := sharesFor(5, 90, 80, 70, 60, 50, 40, 30, 20, 3, math.NaN())
	if len(shares.Parts) != 8 || shares.Others == nil || len(shares.Others.Rows) != 2 {
		t.Fatalf("the shares are %+v", shares)
	}
	if rows := shares.Others.Rows; rows[0].Row != 0 || rows[1].Row != 9 || rows[0].Text != "1.1%" {
		t.Errorf("the others are %+v", rows)
	}
	if len(shares.LeftOut) != 1 || shares.LeftOut[0] != "Stenter 11" {
		t.Errorf("left out are %v", shares.LeftOut)
	}
}

// Ten machines that made nothing are no ten equal parts.
func TestNothingAtAllHasNoParts(t *testing.T) {
	if shares := sharesFor(0, 0, 0); len(shares.Parts) != 0 || shares.Others != nil || len(shares.LeftOut) != 0 {
		t.Errorf("the shares are %+v", shares)
	}
}
