package assistant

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

// Figures come from the platform (spec 045 FR-022, research R5). A number followed by a
// unit or a percent sign must be one a tool returned in the conversation, or one the
// person wrote, allowing for rounding. Dates, counts and names are left alone.

// numberRead is a number as one way of writing numbers reads it, and how far apart the
// numbers are that round to it.
type numberRead struct{ value, step float64 }

// number is a number in a text, with where it ends. "1.234" is two numbers: which one
// depends on the language.
type number struct {
	text       string
	start, end int
	readings   []numberRead
}

// spaces are the ones a number may be written with: plain, no-break and narrow.
const spaces = " \u00a0\u202f"

var (
	numberPattern = regexp.MustCompile(`\d{1,3}(?:[ \x{00a0}\x{202f}'’]\d{3})+(?:[.,]\d+)?|\d+(?:[.,]\d+)*`)
	// What holds digits and is no figure: a time, a date, an identifier.
	notFigures = regexp.MustCompile(`(?i)\d{4}-\d{2}-\d{2}(?:[t ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:z|[+-]\d{2}:?\d{2})?)?|\d{1,2}:\d{2}(?::\d{2})?|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// numbersIn are the numbers a text writes.
func numbersIn(text string) []number {
	// Blanked out rather than cut, so that places in the text stay the same.
	text = notFigures.ReplaceAllStringFunc(text, func(found string) string { return strings.Repeat("_", len(found)) })
	var found []number
	for _, at := range numberPattern.FindAllStringIndex(text, -1) {
		if before, _ := utf8.DecodeLastRuneInString(text[:at[0]]); before == '_' || unicode.IsLetter(before) {
			// Part of a name, such as C3.
			continue
		}
		written := text[at[0]:at[1]]
		one := number{text: written, start: at[0], end: at[1], readings: numberReadings(written)}
		if last := strings.LastIndexAny(written, spaces); last >= 0 {
			// "2 300 kW" may be two numbers beside each other.
			one.readings = append(one.readings, numberReadings(strings.TrimLeft(written[last:], spaces))...)
		}
		found = append(found, one)
	}

	return found
}

func numberReadings(written string) []numberRead {
	digits := strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", "'", "", "’", "").Replace(written)
	var found []numberRead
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
		found = append(found, numberRead{value, step})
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

// figure is a number an answer gives with its unit.
type figure struct {
	// text is how the answer writes it: `8.4 kW`.
	text     string
	readings []numberRead
	// seconds is what a duration comes to and how finely it is given, or nil.
	seconds *numberRead
	// age is whether that is how long ago something was.
	age bool
}

// timeUnits are the units of a duration, in seconds.
var timeUnits = map[string]float64{
	"d": 86400, "day": 86400, "days": 86400, "h": 3600, "hr": 3600, "hrs": 3600, "hour": 3600, "hours": 3600,
	"min": 60, "mins": 60, "minute": 60, "minutes": 60, "s": 1, "sec": 1, "secs": 1, "second": 1, "seconds": 1,
}

var percentUnits = []string{"%", "percentage points", "percent", "per cent"}

// commonUnits are checked even where no tool named them.
var commonUnits = []string{"kW", "MW", "kWh", "MWh", "Wh", "kVA", "kVAr", "°C", "°F", "Hz", "kPa", "hPa", "mbar", "bar", "psi", "rpm", "ppm", "mA", "kV", "mV", "L/min", "m³", "m³/h", "m3/h"}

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

// figuresIn are the numbers an answer gives with one of these units or, when durations
// are checked, as a duration.
func figuresIn(answer string, units []string, durations bool) []figure {
	units = append(slices.Clone(units), percentUnits...)
	var spans []string
	for unit := range timeUnits {
		spans = append(spans, unit)
	}
	found := []figure{}
	numbers := numbersIn(answer)
	for i := 0; i < len(numbers); i++ {
		one := numbers[i]
		if unit, length := unitAfter(answer[one.end:], units); unit != "" {
			found = append(found, figure{text: plain(answer[one.start : one.end+length]), readings: one.readings})

			continue
		}
		unit, length := unitAfter(answer[one.end:], spans)
		if !durations || unit == "" {
			continue
		}
		// "4 d 5 h" is one duration.
		total := numberRead{one.readings[0].value * timeUnits[unit], one.readings[0].step * timeUnits[unit]}
		readings, end := one.readings, one.end+length
		for i+1 < len(numbers) {
			between := strings.Trim(answer[end:numbers[i+1].start], spaces+"*_")
			next, length := unitAfter(answer[numbers[i+1].end:], spans)
			if between != "" && between != "and" && between != "," || next == "" || timeUnits[next] >= timeUnits[unit] {
				break
			}
			i++
			unit, end, readings = next, numbers[i].end+length, nil
			total = numberRead{total.value + numbers[i].readings[0].value*timeUnits[next], numbers[i].readings[0].step * timeUnits[next]}
		}
		age := ageAfter.MatchString(answer[end:])
		if age || !spokenOf(answer[:one.start], answer[end:]) {
			found = append(found, figure{text: plain(answer[one.start:end]), readings: readings, seconds: &total, age: age})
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

func plain(text string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("*", "", "_", "").Replace(text)), " ")
}

// knownFigures are the numbers an answer may give.
type knownFigures struct {
	// numbers are all of them, and written the ones in the person's own words.
	numbers []float64
	written []float64
	seconds []float64
	// ages are how long before now each time a tool returned was.
	ages  []float64
	now   time.Time
	units []string
	// looked is whether stored readings were looked up at all, and timed whether any of
	// what came back is a duration.
	looked, timed bool
}

// notMeasured are the fields of a tool's answer that hold a number and no figure.
var notMeasured = []string{"count", "points", "max_points", "revision", "total", "limit_per_page", "devices"}

func valuesIn(text string) []float64 {
	var found []float64
	for _, each := range numbersIn(text) {
		for _, reading := range each.readings {
			found = append(found, reading.value)
		}
	}

	return found
}

// read takes what a tool answered, or was asked with.
func (k *knownFigures) read(value php.Value, key string) {
	switch v := value.(type) {
	case php.Int, php.Float:
		if slices.Contains(notMeasured, key) {
			return
		}
		number, _ := rules.Numeric(v)
		k.numbers = append(k.numbers, number)
		switch {
		case strings.HasSuffix(key, "duration_ms"):
			k.seconds, k.timed = append(k.seconds, number/1000), true
		case strings.HasSuffix(key, "_seconds"):
			k.seconds = append(k.seconds, number)
		}
	case string:
		if at, isTime := rules.ParseTime(v); isTime {
			k.ages = append(k.ages, k.now.Sub(at).Seconds())
		}
		if key == "unit" {
			k.unit(v)
		} else {
			k.numbers = append(k.numbers, valuesIn(v)...)
		}
	case php.List:
		for _, each := range v {
			k.read(each, key)
		}
	case *php.Object:
		if v.Values["unit"] == php.Value("s") {
			for _, name := range []string{"values", "difference", "value"} {
				for _, each := range append(values(v.Values[name]), v.Values[name]) {
					switch each.(type) {
					case php.Int, php.Float:
						number, _ := rules.Numeric(each)
						k.seconds, k.timed = append(k.seconds, number), true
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
			k.seconds = append(k.seconds, until.Sub(since).Seconds())
		}
		for _, name := range v.Keys {
			k.read(v.Values[name], name)
		}
	}
}

// unit adds a unit and the ones it scales to: a tool that says kW gives no figure in W.
func (k *knownFigures) unit(unit string) {
	unit = strings.TrimSpace(unit)
	if unit == "" || unit == "s" || slices.Contains(k.units, unit) {
		return
	}
	k.units = append(k.units, unit)
	base := unit
	if len(unit) > 1 && strings.ContainsAny(unit[:1], "kMGm") {
		base = unit[1:]
	}
	if slices.Contains([]string{"W", "Wh", "V", "VA", "A", "Pa", "Hz", "g", "L"}, base) {
		for _, prefix := range []string{"", "k", "M", "G", "m"} {
			k.units = append(k.units, prefix+base)
		}
	}
}

// near is whether a number is another one rounded, whatever its sign: "17% lower" is -17.
func near(written numberRead, known, slack float64) bool {
	known = math.Abs(known)

	return math.Abs(known-written.value) <= written.step/2+slack+1e-9*max(1, known)
}

func (k *knownFigures) holds(one figure) bool {
	numbers := k.numbers
	if one.seconds != nil {
		// A bare 5 somewhere in an answer does not make five days.
		numbers = k.written
	}
	for _, written := range one.readings {
		if slices.ContainsFunc(numbers, func(known float64) bool { return near(written, known, 0) }) {
			return true
		}
	}

	if one.age {
		// "2 days ago" is said of anything from two days to three.
		return slices.ContainsFunc(k.ages, func(known float64) bool { return near(*one.seconds, known, one.seconds.step/2+30) })
	}

	return one.seconds != nil && slices.ContainsFunc(k.seconds, func(known float64) bool { return near(*one.seconds, known, 0.5) })
}

// unconfirmedIn are the figures of an answer that match nothing a tool returned in the
// conversation and nothing the person wrote. The first messages, as many as earlier, were
// there before the reply. doubted are the ones an earlier answer was
// kept with, which its being said before does not confirm. An answer in a conversation
// that looked nothing up is not checked: its figures are the guides' or the person's.
func unconfirmedIn(answer string, messages []chatMessage, earlier int, doubted []string, now time.Time) []string {
	known := knownFigures{now: now}
	read := func(value php.Value) {
		if text, isText := value.(string); isText {
			if inside, isJSON := php.Decode([]byte(text)); isJSON {
				value = inside
			}
		}
		known.read(value, "")
	}
	for i := range messages {
		message := &messages[i]
		if message.Role == roleUser {
			known.written = append(known.written, valuesIn(message.Text)...)
		}
		for _, call := range message.Calls {
			if limit := lookup(call.Arguments, "limit"); limit != nil && call.Name == compareTool {
				known.read(limit, "")
			}
		}
		for _, result := range message.Results {
			if result.Failed || result.Denied {
				continue
			}
			known.looked = known.looked || looksUp(result.Call.Name)
			read(result.Result)
		}
	}
	if !known.looked {
		return nil
	}
	known.units = append(known.units, commonUnits...)
	known.numbers = append(known.numbers, known.written...)
	// The model is not told every earlier tool answer again, but it is told what it said.
	for i := range messages[:earlier] {
		if messages[i].Role != roleAssistant {
			continue
		}
		for _, one := range figuresIn(messages[i].Text, known.units, true) {
			if slices.Contains(doubted, one.text) {
				continue
			}
			for _, reading := range one.readings {
				known.numbers = append(known.numbers, reading.value)
			}
			switch {
			case one.age:
				known.ages = append(known.ages, one.seconds.value)
			case one.seconds != nil:
				known.seconds = append(known.seconds, one.seconds.value)
			}
		}
	}
	var missing []string
	for _, one := range figuresIn(answer, known.units, known.timed || len(known.ages) > 0) {
		if one.seconds != nil && !one.age && !known.timed {
			continue
		}
		if !known.holds(one) && !slices.Contains(missing, one.text) {
			missing = append(missing, one.text)
		}
	}

	return missing
}

// looksUp is whether a tool answers with what the organization stored.
func looksUp(name string) bool {
	return name == compareTool || name == totalUsageTool || slices.ContainsFunc(readingTools, func(each struct {
		name string
		run  reads
	}) bool {
		return each.name == name && name != listSitesTool && name != findDevicesTool
	})
}
