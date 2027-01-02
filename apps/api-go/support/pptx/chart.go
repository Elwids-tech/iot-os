package pptx

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Kind is how a chart is drawn.
type Kind int

const (
	// Bars lie, with the first category at the top.
	Bars Kind = iota
	// Columns stand. A series that is a Rule is a line across them.
	Columns
	// Lines go through points with a moment each.
	Lines
	// Pie and Ring are the parts of a whole.
	Pie
	Ring
)

// Chart is a chart with its data.
type Chart struct {
	Title      string
	Kind       Kind
	Categories []string
	Series     []Series
	// The axis of values. Step is 0 to let the program choose.
	Lowest, Highest, Step float64
	// Format is how the axis and the labels of parts write a number, such as #,##0.0.
	Format string
	// The axis of moments, as days of a sheet (see Day), for Lines.
	From, To, Every float64
	DayFormat       string
	// Skip writes every so manyth category under Columns.
	Skip      int
	Described string
}

// Series is one set of values, null for none.
type Series struct {
	Name   string
	Values []*float64
	// At are the moments of the values, for Lines.
	At    []float64
	Color Color
	// Width is a line's, in points, and Dashed breaks it.
	Width  float64
	Dashed bool
	Rule   bool
	// Colors are of single values: the parts of a whole, or a bar unlike the others. An empty one
	// is the series' own. Labels are the colours of the texts on the parts, empty for no text.
	Colors, Labels []Color
}

// Day is a moment as a sheet counts it: days since the end of 1899, in the moment's own zone.
func Day(at time.Time) float64 {
	_, offset := at.Zone()

	return 25569 + float64(at.Unix()+int64(offset))/86400
}

const (
	chartText = 1100
	sheetName = "Data"
)

func textLook(size int, color Color) string {
	return fmt.Sprintf(`<c:txPr><a:bodyPr/><a:lstStyle/><a:p><a:pPr><a:defRPr sz="%d" b="0">%s</a:defRPr></a:pPr><a:endParaRPr lang="en-GB"/></a:p></c:txPr>`, size, color.fill())
}

// xml is the chart's part and the sheet behind it.
func (c Chart) xml() (string, *sheet) {
	data := c.sheet()
	plot, keys := &strings.Builder{}, len(c.Series) > 1
	switch c.Kind {
	case Bars, Columns:
		c.bars(plot, data)
	case Lines:
		c.lines(plot, data)
	case Pie, Ring:
		c.parts(plot, data)
		keys = false
	}
	title := `<c:autoTitleDeleted val="1"/>`
	if c.Title != "" {
		title = fmt.Sprintf(`<c:title><c:tx><c:rich><a:bodyPr/><a:lstStyle/><a:p><a:pPr><a:defRPr sz="1200" b="1"/></a:pPr><a:r><a:rPr lang="en-GB" sz="1200" b="1">%s</a:rPr><a:t>%s</a:t></a:r></a:p></c:rich></c:tx><c:overlay val="0"/></c:title><c:autoTitleDeleted val="0"/>`, Ink.fill(), escaped(c.Title))
	}
	legend := ""
	if keys {
		legend = `<c:legend><c:legendPos val="t"/><c:overlay val="0"/>` + textLook(chartText, Muted) + `</c:legend>`
	}

	return `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="` + relationships + `"><c:date1904 val="0"/><c:roundedCorners val="0"/><c:chart>` + title + `<c:plotArea><c:layout/>` +
		plot.String() + `<c:spPr><a:noFill/></c:spPr></c:plotArea>` + legend + `<c:plotVisOnly val="1"/><c:dispBlanksAs val="gap"/></c:chart><c:spPr><a:noFill/><a:ln><a:noFill/></a:ln></c:spPr>` + textLook(chartText, Ink) +
		`<c:externalData r:id="rId1"><c:autoUpdate val="0"/></c:externalData></c:chartSpace>`, data
}

// named starts a series with its name and look.
func named(out *strings.Builder, i, column int, one Series, look string) {
	fmt.Fprintf(out, `<c:ser><c:idx val="%d"/><c:order val="%d"/><c:tx><c:strRef><c:f>%s!$%s$1</c:f><c:strCache><c:ptCount val="1"/><c:pt idx="0"><c:v>%s</c:v></c:pt></c:strCache></c:strRef></c:tx>%s`, i, i, sheetName, columnName(column), escaped(one.Name), look)
}

func lineLook(one Series) string {
	dash := ""
	if one.Dashed {
		dash = `<a:prstDash val="dash"/>`
	}

	return fmt.Sprintf(`<c:spPr><a:ln w="%d" cap="rnd">%s%s<a:round/></a:ln></c:spPr><c:marker><c:symbol val="none"/></c:marker>`, emu(max(one.Width, 0.75)), one.Color.fill(), dash)
}

// numbers are the values of a column of the sheet.
func numbers(out *strings.Builder, tag string, column int, values []*float64, format string) {
	fmt.Fprintf(out, `<c:%s><c:numRef><c:f>%s!$%s$2:$%s$%d</c:f><c:numCache><c:formatCode>%s</c:formatCode><c:ptCount val="%d"/>`, tag, sheetName, columnName(column), columnName(column), max(len(values), 1)+1, escaped(format), len(values))
	for i, value := range values {
		if value != nil {
			fmt.Fprintf(out, `<c:pt idx="%d"><c:v>%s</c:v></c:pt>`, i, digits(*value))
		}
	}
	fmt.Fprintf(out, `</c:numCache></c:numRef></c:%s>`, tag)
}

func (c Chart) categories(out *strings.Builder) {
	fmt.Fprintf(out, `<c:cat><c:strRef><c:f>%s!$A$2:$A$%d</c:f><c:strCache><c:ptCount val="%d"/>`, sheetName, max(len(c.Categories), 1)+1, len(c.Categories))
	for i, name := range c.Categories {
		fmt.Fprintf(out, `<c:pt idx="%d"><c:v>%s</c:v></c:pt>`, i, escaped(name))
	}
	out.WriteString(`</c:strCache></c:strRef></c:cat>`)
}

func (c Chart) bars(out *strings.Builder, data *sheet) {
	direction, across, up := "bar", "l", "b"
	if c.Kind == Columns {
		direction, across, up = "col", "b", "l"
	}
	fmt.Fprintf(out, `<c:barChart><c:barDir val="%s"/><c:grouping val="clustered"/><c:varyColors val="0"/>`, direction)
	bars, rules := 0, false
	for i, one := range c.Series {
		if one.Rule {
			rules = true

			continue
		}
		bars++
		named(out, i, i+1, one, `<c:spPr>`+one.Color.fill()+`</c:spPr><c:invertIfNegative val="0"/>`)
		for n, color := range one.Colors {
			if color.Name != "" {
				fmt.Fprintf(out, `<c:dPt><c:idx val="%d"/><c:invertIfNegative val="0"/><c:bubble3D val="0"/><c:spPr>%s</c:spPr></c:dPt>`, n, color.fill())
			}
		}
		c.categories(out)
		numbers(out, "val", i+1, one.Values, data.format)
		out.WriteString(`</c:ser>`)
	}
	gap := 60
	if c.Kind == Columns && len(c.Categories) > 20 {
		gap = 30
	}
	fmt.Fprintf(out, `<c:gapWidth val="%d"/><c:overlap val="0"/><c:axId val="1001"/><c:axId val="1002"/></c:barChart>`, gap)
	if rules {
		out.WriteString(`<c:lineChart><c:grouping val="standard"/><c:varyColors val="0"/>`)
		for i, one := range c.Series {
			if one.Rule {
				named(out, i, i+1, one, lineLook(one))
				c.categories(out)
				numbers(out, "val", i+1, one.Values, data.format)
				out.WriteString(`<c:smooth val="0"/></c:ser>`)
			}
		}
		out.WriteString(`<c:marker val="1"/><c:axId val="1001"/><c:axId val="1002"/></c:lineChart>`)
	}
	// The first bar stands at the top, so its axis runs down, and the values stay below.
	order, cross, skip := "minMax", "min", ""
	if c.Kind == Bars {
		order, cross = "maxMin", "max"
	}
	if c.Skip > 1 {
		skip = fmt.Sprintf(`<c:tickLblSkip val="%d"/><c:tickMarkSkip val="%d"/>`, c.Skip, c.Skip)
	}
	fmt.Fprintf(out, `<c:catAx><c:axId val="1001"/><c:scaling><c:orientation val="%s"/></c:scaling><c:delete val="0"/><c:axPos val="%s"/><c:numFmt formatCode="General" sourceLinked="0"/><c:majorTickMark val="none"/><c:minorTickMark val="none"/><c:tickLblPos val="low"/><c:spPr><a:ln w="9525">%s</a:ln></c:spPr>%s<c:crossAx val="1002"/><c:crosses val="autoZero"/><c:auto val="0"/><c:lblAlgn val="ctr"/><c:lblOffset val="60"/>%s<c:noMultiLvlLbl val="1"/></c:catAx>`,
		order, across, Color{Name: "tx2", Light: 40}.fill(), textLook(chartText, Ink), skip)
	c.values(out, "1002", "1001", up, cross, "between")
}

// values is the axis of the values.
func (c Chart) values(out *strings.Builder, id, other, side, cross, between string) {
	step := ""
	if c.Step > 0 {
		step = `<c:majorUnit val="` + digits(c.Step) + `"/>`
	}
	fmt.Fprintf(out, `<c:valAx><c:axId val="%s"/><c:scaling><c:orientation val="minMax"/><c:max val="%s"/><c:min val="%s"/></c:scaling><c:delete val="0"/><c:axPos val="%s"/><c:majorGridlines><c:spPr><a:ln w="6350">%s</a:ln></c:spPr></c:majorGridlines><c:numFmt formatCode="%s" sourceLinked="0"/><c:majorTickMark val="none"/><c:minorTickMark val="none"/><c:tickLblPos val="nextTo"/><c:spPr><a:ln><a:noFill/></a:ln></c:spPr>%s<c:crossAx val="%s"/><c:crosses val="%s"/><c:crossBetween val="%s"/>%s</c:valAx>`,
		id, digits(c.Highest), digits(c.Lowest), side, Color{Name: "tx2", Light: 75}.fill(), escaped(c.format()), textLook(chartText-100, Muted), other, cross, between, step)
}

func (c Chart) format() string {
	if c.Format == "" {
		return "General"
	}

	return c.Format
}

func (c Chart) lines(out *strings.Builder, data *sheet) {
	out.WriteString(`<c:scatterChart><c:scatterStyle val="lineMarker"/><c:varyColors val="0"/>`)
	for i, one := range c.Series {
		named(out, i, 2*i+1, one, lineLook(one))
		at := make([]*float64, len(one.At))
		for n := range one.At {
			at[n] = &one.At[n]
		}
		numbers(out, "xVal", 2*i, at, c.DayFormat)
		numbers(out, "yVal", 2*i+1, one.Values, data.format)
		out.WriteString(`<c:smooth val="0"/></c:ser>`)
	}
	step := ""
	if c.Every > 0 {
		step = `<c:majorUnit val="` + digits(c.Every) + `"/>`
	}
	fmt.Fprintf(out, `<c:axId val="1001"/><c:axId val="1002"/></c:scatterChart><c:valAx><c:axId val="1001"/><c:scaling><c:orientation val="minMax"/><c:max val="%s"/><c:min val="%s"/></c:scaling><c:delete val="0"/><c:axPos val="b"/><c:numFmt formatCode="%s" sourceLinked="0"/><c:majorTickMark val="out"/><c:minorTickMark val="none"/><c:tickLblPos val="low"/><c:spPr><a:ln w="9525">%s</a:ln></c:spPr>%s<c:crossAx val="1002"/><c:crosses val="min"/><c:crossBetween val="midCat"/>%s</c:valAx>`,
		digits(c.To), digits(c.From), escaped(c.DayFormat), Color{Name: "tx2", Light: 40}.fill(), textLook(chartText-100, Muted), step)
	c.values(out, "1002", "1001", "l", "min", "midCat")
}

func (c Chart) parts(out *strings.Builder, data *sheet) {
	tag := "pieChart"
	if c.Kind == Ring {
		tag = "doughnutChart"
	}
	fmt.Fprintf(out, `<c:%s><c:varyColors val="1"/>`, tag)
	for i, one := range c.Series {
		named(out, i, i+1, one, "")
		for n, color := range one.Colors {
			fmt.Fprintf(out, `<c:dPt><c:idx val="%d"/><c:bubble3D val="0"/><c:spPr>%s<a:ln w="19050">%s</a:ln></c:spPr></c:dPt>`, n, color.fill(), Paper.fill())
		}
		const shown = `<c:showLegendKey val="0"/><c:showVal val="1"/><c:showCatName val="0"/><c:showSerName val="0"/><c:showPercent val="0"/><c:showBubbleSize val="0"/>`
		number := `<c:numFmt formatCode="` + escaped(c.format()) + `" sourceLinked="0"/><c:spPr><a:noFill/><a:ln><a:noFill/></a:ln></c:spPr>`
		out.WriteString(`<c:dLbls>`)
		for n, color := range one.Labels {
			if color.Name == "" {
				fmt.Fprintf(out, `<c:dLbl><c:idx val="%d"/><c:delete val="1"/></c:dLbl>`, n)

				continue
			}
			fmt.Fprintf(out, `<c:dLbl><c:idx val="%d"/>%s%s%s</c:dLbl>`, n, number, strings.Replace(textLook(1200, color), `b="0"`, `b="1"`, 1), shown)
		}
		out.WriteString(number + textLook(1200, Ink) + shown + `<c:showLeaderLines val="0"/></c:dLbls>`)
		c.categories(out)
		numbers(out, "val", i+1, one.Values, data.format)
		out.WriteString(`</c:ser>`)
	}
	out.WriteString(`<c:firstSliceAng val="0"/>`)
	if c.Kind == Ring {
		out.WriteString(`<c:holeSize val="56"/>`)
	}
	fmt.Fprintf(out, `</c:%s>`, tag)
}

/* ------------------------------------------------------------ the sheet */

// sheet is what stands behind a chart: a row of names, then the values.
type sheet struct {
	format, dayFormat string
	names             []string
	// texts is the first column, null for a chart of moments.
	texts   []string
	columns [][]*float64
	// days are the columns that hold moments.
	days map[int]bool
}

func (c Chart) sheet() *sheet {
	made := &sheet{format: "General", dayFormat: c.DayFormat, days: map[int]bool{}}
	if c.Kind == Pie || c.Kind == Ring {
		made.format = c.format()
	}
	if c.Kind != Lines {
		made.names, made.texts = []string{""}, append([]string{}, c.Categories...)
	}
	for _, one := range c.Series {
		if c.Kind == Lines {
			at := make([]*float64, len(one.At))
			for i := range one.At {
				at[i] = &one.At[i]
			}
			made.days[len(made.columns)] = true
			made.names, made.columns = append(made.names, "When"), append(made.columns, at)
		}
		made.names, made.columns = append(made.names, one.Name), append(made.columns, one.Values)
	}

	return made
}

// workbook is the sheet as a file of its own.
func (s *sheet) workbook(at time.Time) ([]byte, error) {
	files := newArchive(at)
	const main, book = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`, "application/vnd.openxmlformats-officedocument.spreadsheetml."
	files.add("[Content_Types].xml", []byte(head+`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="`+book+`sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="`+book+`worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="`+book+`styles+xml"/></Types>`))
	files.add("_rels/.rels", relations{{"officeDocument", "xl/workbook.xml"}}.bytes())
	files.add("xl/workbook.xml", []byte(head+`<workbook `+main+` xmlns:r="`+relationships+`"><sheets><sheet name="`+sheetName+`" sheetId="1" r:id="rId1"/></sheets></workbook>`))
	files.add("xl/_rels/workbook.xml.rels", relations{{"worksheet", "worksheets/sheet1.xml"}, {"styles", "styles.xml"}}.bytes())
	formats := fmt.Sprintf(`<numFmts count="2"><numFmt numFmtId="164" formatCode="%s"/><numFmt numFmtId="165" formatCode="yyyy\-mm\-dd\ hh:mm"/></numFmts>`, escaped(s.format))
	files.add("xl/styles.xml", []byte(head+`<styleSheet `+main+`>`+formats+`<fonts count="1"><font><sz val="11"/><name val="Arial"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="3"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/><xf numFmtId="165" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`))
	rows := len(s.texts)
	for _, column := range s.columns {
		rows = max(rows, len(column))
	}
	out := &strings.Builder{}
	fmt.Fprintf(out, `<worksheet %s><cols><col min="1" max="%d" width="24" customWidth="1"/></cols><sheetData><row r="1">`, main, max(len(s.names), 1))
	text := func(column, row int, value string) {
		fmt.Fprintf(out, `<c r="%s%d" t="inlineStr"><is><t>%s</t></is></c>`, columnName(column), row, escaped(value))
	}
	for i, name := range s.names {
		if name != "" {
			text(i, 1, name)
		}
	}
	out.WriteString(`</row>`)
	first := len(s.names) - len(s.columns)
	for n := range rows {
		fmt.Fprintf(out, `<row r="%d">`, n+2)
		if n < len(s.texts) {
			text(0, n+2, s.texts[n])
		}
		for i, column := range s.columns {
			if n >= len(column) || column[n] == nil {
				continue
			}
			style := 1
			if s.days[i] {
				style = 2
			}
			fmt.Fprintf(out, `<c r="%s%d" s="%d"><v>%s</v></c>`, columnName(first+i), n+2, style, digits(*column[n]))
		}
		out.WriteString(`</row>`)
	}
	out.WriteString(`</sheetData></worksheet>`)
	files.add("xl/worksheets/sheet1.xml", []byte(head+out.String()))

	return files.bytes()
}

// columnName is a column's letters, counted from 0.
func columnName(i int) string {
	name := ""
	for i++; i > 0; i = (i - 1) / 26 {
		name = string(rune('A'+(i-1)%26)) + name
	}

	return name
}

func digits(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
