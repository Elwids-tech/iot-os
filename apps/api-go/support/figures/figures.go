// Package figures finds the numbers with a unit in a text and holds them against the ones that
// are known, allowing for rounding and for the ways numbers are written. The portal's assistant
// checks its answers with it (spec 045, FR-022), and a report the texts of an agent (spec 046,
// FR-027). Dates, counts and names are left alone.
package figures

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"app/support/php"
	"app/support/rules"
)

// Read is a number as one way of writing numbers reads it, and how far apart the
// numbers are that round to it.
type Read struct{ Value, Step float64 }

// Number is a number in a text, with where it ends. "1.234" is two numbers: which one
// depends on the language.
type Number struct {
	Text       string
	Start, End int
	Readings   []Read
}

// spaces are the ones a number may be written with: plain, no-break and narrow.
const spaces = " \u00a0\u202f"

var (
	numberPattern = regexp.MustCompile(`\d{1,3}(?:[ \x{00a0}\x{202f}'’]\d{3})+(?:[.,]\d+)?|\d+(?:[.,]\d+)*`)
	// What holds digits and is no figure: a time, a date, an identifier.
	notFigures = regexp.MustCompile(`(?i)\d{4}-\d{2}-\d{2}(?:[t ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:z|[+-]\d{2}:?\d{2})?)?|\d{1,2}:\d{2}(?::\d{2})?|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// Numbers are the numbers a text writes.
func Numbers(text string) []Number {
	// Blanked out rather than cut, so that places in the text stay the same.
	text = notFigures.ReplaceAllStringFunc(text, func(found string) string { return strings.Repeat("_", len(found)) })
	var found []Number
	for _, at := range numberPattern.FindAllStringIndex(text, -1) {
		if before, _ := utf8.DecodeLastRuneInString(text[:at[0]]); before == '_' || unicode.IsLetter(before) {
			// Part of a name, such as C3.
			continue
		}
		written := text[at[0]:at[1]]
		one := Number{Text: written, Start: at[0], End: at[1], Readings: numberReadings(written)}
		if last := strings.LastIndexAny(written, spaces); last >= 0 {
			// "2 300 kW" may be two numbers beside each other.
			one.Readings = append(one.Readings, numberReadings(strings.TrimLeft(written[last:], spaces))...)
		}
		found = append(found, one)
	}

	return found
}

func numberReadings(written string) []Read {
	digits := strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", "'", "", "’", "").Replace(written)
	var found []Read
	add := func(text string, decimals int) {
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return
		}
		step := math.Pow10(-decimals)
		if decimals == 0 {
			// "About 1,200": the zeros at the end may be rounding, not of more than a tenth.
			for wide := step * 10; value > 0 && math.Mod(value, wide) == 0 && wide <= value/10; wide *= 10 {
				step = wide
			}
		}
		found = append(found, Read{value, step})
	}
	last := strings.LastIndexAny(digits, ".,")
	if last < 0 {
		add(digits, 0)

		return found
	}
	mark, decimals := digits[last:last+1], len(digits)-last-1
	whole := strings.NewReplacer(".", "", ",", "").Replace(digits[:last])
	if strings.Count(digits, mark) == 1 {
		add(whole+"."+digits[last+1:], decimals)
	}
	if decimals == 3 && !strings.ContainsAny(strings.ReplaceAll(digits, mark, ""), ".,") {
		add(strings.ReplaceAll(digits, mark, ""), 0)
	}

	return found
}

// Figure is a number an answer gives with its unit.
type Figure struct {
	// Text is how the answer writes it: `8.4 kW`.
	Text     string
	Readings []Read
	// Seconds is what a duration comes to and how finely it is given, or nil.
	Seconds *Read
	// Age is whether that is how long ago something was.
	Age bool
}

// timeUnits are the units of a duration, in seconds.
var timeUnits = map[string]float64{
	"d": 86400, "day": 86400, "days": 86400, "h": 3600, "hr": 3600, "hrs": 3600, "hour": 3600, "hours": 3600,
	"min": 60, "mins": 60, "minute": 60, "minutes": 60, "s": 1, "sec": 1, "secs": 1, "second": 1, "seconds": 1,
}

var percentUnits = []string{"%", "percentage points", "percent", "per cent"}

// CommonUnits are checked even where no tool named them.
var CommonUnits = []string{"kW", "MW", "kWh", "MWh", "Wh", "kVA", "kVAr", "°C", "°F", "Hz", "kPa", "hPa", "mbar", "bar", "psi", "rpm", "ppm", "mA", "kV", "mV", "L/min", "m³", "m³/h", "m3/h"}

// unitAfter is which unit a text goes on with after a number, and where it ends.
func unitAfter(text string, units []string) (string, int) {
	// "**8.4** kW" is one figure.
	rest := strings.TrimLeft(text, spaces+"*_")
	skipped := len(text) - len(rest)
	longest := ""
	for _, unit := range units {
		if len(unit) <= len(longest) || !strings.HasPrefix(rest, unit) {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(rest[len(unit):]); (unicode.IsLetter(next) || unicode.IsDigit(next)) && unit != "%" {
			continue
		}
		longest = unit
	}

	return longest, skipped + len(longest)
}

// In are the numbers an answer gives with one of these units or, when durations
// are checked, as a duration.
func In(answer string, units []string, durations bool) []Figure {
	units = append(slices.Clone(units), percentUnits...)
	var spans []string
	for unit := range timeUnits {
		spans = append(spans, unit)
	}
	found := []Figure{}
	numbers := Numbers(answer)
	for i := 0; i < len(numbers); i++ {
		one := numbers[i]
		if unit, length := unitAfter(answer[one.End:], units); unit != "" {
			found = append(found, Figure{Text: Plain(answer[one.Start : one.End+length]), Readings: one.Readings})

			continue
		}
		unit, length := unitAfter(answer[one.End:], spans)
		if !durations || unit == "" {
			continue
		}
		// "4 d 5 h" is one duration.
		total := Read{one.Readings[0].Value * timeUnits[unit], one.Readings[0].Step * timeUnits[unit]}
		readings, end := one.Readings, one.End+length
		for i+1 < len(numbers) {
			between := strings.Trim(answer[end:numbers[i+1].Start], spaces+"*_")
			next, length := unitAfter(answer[numbers[i+1].End:], spans)
			if between != "" && between != "and" && between != "," || next == "" || timeUnits[next] >= timeUnits[unit] {
				break
			}
			i++
			unit, end, readings = next, numbers[i].End+length, nil
			total = Read{total.Value + numbers[i].Readings[0].Value*timeUnits[next], numbers[i].Readings[0].Step * timeUnits[next]}
		}
		age := ageAfter.MatchString(answer[end:])
		if age || !spokenOf(answer[:one.Start], answer[end:]) {
			found = append(found, Figure{Text: Plain(answer[one.Start:end]), Readings: readings, Seconds: &total, Age: age})
		}
	}

	return found
}

var (
	periodBefore = regexp.MustCompile(`(?i)(?:last|past|previous|next|first|final|every|each|per|of)[\s*_]+(?:the[\s*_]+)?$`)
	offsetAfter  = regexp.MustCompile(`(?i)^[\s*_]*(?:earlier|later|before|after)\b`)
	ageAfter     = regexp.MustCompile(`(?i)^[\s*_]*(?:ago|old)\b`)
)

// spokenOf is whether a duration names a period, not what was measured: "the last 7 days",
// "2 hours later".
func spokenOf(before, after string) bool {
	return periodBefore.MatchString(before) || offsetAfter.MatchString(after)
}

// Plain is a text without the marks of its formatting, as a Figure's Text is written.
func Plain(text string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("*", "", "_", "").Replace(text)), " ")
}

// Known are the numbers an answer may give.
type Known struct {
	// Numbers are all of them, and Written the ones in the person's own words.
	Numbers []float64
	Written []float64
	Seconds []float64
	// Ages are how long before Now each time a tool returned was.
	Ages  []float64
	Now   time.Time
	Units []string
	// Timed is whether any of what came back is a duration.
	Timed bool
}

// notMeasured are the fields of a tool's answer that hold a number and no figure.
var notMeasured = []string{"count", "points", "max_points", "revision", "total", "limit_per_page", "devices"}

// Values are the numbers a text writes, as every way of writing numbers reads them.
func Values(text string) []float64 {
	var found []float64
	for _, each := range Numbers(text) {
		for _, reading := range each.Readings {
			found = append(found, reading.Value)
		}
	}

	return found
}

// Read takes what a tool answered, or was asked with.
func (k *Known) Read(value php.Value, key string) {
	switch v := value.(type) {
	case php.Int, php.Float:
		if slices.Contains(notMeasured, key) {
			return
		}
		number, _ := rules.Numeric(v)
		k.Numbers = append(k.Numbers, number)
		switch {
		case strings.HasSuffix(key, "duration_ms"):
			k.Seconds, k.Timed = append(k.Seconds, number/1000), true
		case strings.HasSuffix(key, "_seconds"):
			k.Seconds = append(k.Seconds, number)
		}
	case string:
		if at, isTime := rules.ParseTime(v); isTime {
			k.Ages = append(k.Ages, k.Now.Sub(at).Seconds())
		}
		if key == "unit" {
			k.Unit(v)
		} else {
			k.Numbers = append(k.Numbers, Values(v)...)
		}
	case php.List:
		for _, each := range v {
			k.Read(each, key)
		}
	case *php.Object:
		if v.Values["unit"] == php.Value("s") {
			for _, name := range []string{"values", "difference", "value"} {
				for _, each := range append(inside(v.Values[name]), v.Values[name]) {
					switch each.(type) {
					case php.Int, php.Float:
						number, _ := rules.Numeric(each)
						k.Seconds, k.Timed = append(k.Seconds, number), true
					}
				}
			}
		}
		from, starts := v.Values["from"].(string)
		to, ends := v.Values["to"].(string)
		if starts && ends {
			// How long a period is, is no measurement.
			since, _ := rules.ParseTime(from)
			until, _ := rules.ParseTime(to)
			k.Seconds = append(k.Seconds, until.Sub(since).Seconds())
		}
		for _, name := range v.Keys {
			k.Read(v.Values[name], name)
		}
	}
}

// Unit adds a unit and the ones it scales to: a tool that says kW gives no figure in W.
func (k *Known) Unit(unit string) {
	unit = strings.TrimSpace(unit)
	if unit == "" || unit == "s" || slices.Contains(k.Units, unit) {
		return
	}
	k.Units = append(k.Units, unit)
	base := unit
	if len(unit) > 1 && strings.ContainsAny(unit[:1], "kMGm") {
		base = unit[1:]
	}
	if slices.Contains([]string{"W", "Wh", "V", "VA", "A", "Pa", "Hz", "g", "L"}, base) {
		for _, prefix := range []string{"", "k", "M", "G", "m"} {
			k.Units = append(k.Units, prefix+base)
		}
	}
}

// near is whether a number is another one rounded, whatever its sign: "17% lower" is -17.
func near(written Read, known, slack float64) bool {
	known = math.Abs(known)

	return math.Abs(known-written.Value) <= written.Step/2+slack+1e-9*max(1, known)
}

// Holds is whether an answer may give the figure.
func (k *Known) Holds(one Figure) bool {
	numbers := k.Numbers
	if one.Seconds != nil {
		// A bare 5 somewhere in an answer does not make five days.
		numbers = k.Written
	}
	for _, written := range one.Readings {
		if slices.ContainsFunc(numbers, func(known float64) bool { return near(written, known, 0) }) {
			return true
		}
	}

	if one.Age {
		// "2 days ago" is said of anything from two days to three.
		return slices.ContainsFunc(k.Ages, func(known float64) bool { return near(*one.Seconds, known, one.Seconds.Step/2+30) })
	}

	return one.Seconds != nil && slices.ContainsFunc(k.Seconds, func(known float64) bool { return near(*one.Seconds, known, 0.5) })
}

// inside are the items of a list or an object, none of anything else.
func inside(value php.Value) php.List {
	list := php.List{}
	if items, isArray := php.ObjectOf(value); isArray {
		for _, key := range items.Keys {
			list = append(list, items.Values[key])
		}
	}

	return list
}
