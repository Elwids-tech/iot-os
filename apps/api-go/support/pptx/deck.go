// Package pptx writes presentations that a person can edit (spec 046, research R14): text, tables
// and charts are PowerPoint's own objects, and every colour and font is the theme's, so that
// another template recolours them. It writes only the parts of the format this needs.
package pptx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"image/png"
	"math"
	"strconv"
	"strings"
	"time"
)

// A slide is 13.33 by 7.5 inches. Every place on it is in points from its top left corner.
const (
	Width  = 960.0
	Height = 540.0
	// Edge is the room at the sides.
	Edge = 48.0
)

const (
	titleTop, titleHigh = 34.0, 62.0
	logoWide, logoHigh  = 150.0, 32.0
	relationships       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	head                = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	spaces              = ` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="` + relationships + `" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	noGroup             = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/><a:chOff x="0" y="0"/><a:chExt cx="0" cy="0"/></a:xfrm></p:grpSpPr>`
	colorMap            = `bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"`
)

// Theme is the look a deck starts with: hexadecimal colours and a font.
type Theme struct {
	Ink, Paper, Muted, Tint string
	Accents                 [6]string
	Font                    string
}

// Deck is a presentation.
type Deck struct {
	title, author string
	at            time.Time
	theme         Theme
	logo          []byte
	logoAcross    float64
	slides        []*Slide
	charts        []Chart
}

// New starts a deck. A logo is a PNG, empty for none. It stands on the master, so another
// template takes it away with the rest of the look.
func New(title, author string, at time.Time, theme Theme, logo []byte) (*Deck, error) {
	d := &Deck{title: title, author: author, at: at.UTC(), theme: theme, logo: logo}
	if len(logo) > 0 {
		size, err := png.DecodeConfig(bytes.NewReader(logo))
		if err != nil {
			return nil, fmt.Errorf("the logo of a presentation: %w", err)
		}
		d.logoAcross = min(logoWide, logoHigh*float64(size.Width)/float64(max(size.Height, 1)))
	}

	return d, nil
}

// Slide adds a slide.
func (d *Deck) Slide() *Slide {
	s := &Slide{deck: d}
	d.slides = append(d.slides, s)

	return s
}

// Slides is how many there are.
func (d *Deck) Slides() int { return len(d.slides) }

// TitleWide is the room for a title beside the logo.
func (d *Deck) TitleWide() float64 {
	if d.logoAcross == 0 {
		return Width - 2*Edge
	}

	return Width - 2*Edge - d.logoAcross - 24
}

// Bytes is the file. The same deck gives the same bytes.
func (d *Deck) Bytes() ([]byte, error) {
	files := newArchive(d.at)
	types := &strings.Builder{}
	part := func(path, kind, content string) {
		fmt.Fprintf(types, `<Override PartName="/%s" ContentType="application/vnd.openxmlformats-%s+xml"/>`, path, kind)
		files.add(path, []byte(head+content))
	}
	const show = "officedocument.presentationml."
	part("ppt/presentation.xml", show+"presentation.main", d.presentation())
	links := relations{{"slideMaster", "slideMasters/slideMaster1.xml"}, {"notesMaster", "notesMasters/notesMaster1.xml"}, {"theme", "theme/theme1.xml"}}
	for i := range d.slides {
		links = append(links, relation{"slide", fmt.Sprintf("slides/slide%d.xml", i+1)})
	}
	files.add("ppt/_rels/presentation.xml.rels", links.bytes())
	part("ppt/theme/theme1.xml", "officedocument.theme", d.theme.xml())
	part("ppt/theme/theme2.xml", "officedocument.theme", d.theme.xml())
	part("ppt/slideMasters/slideMaster1.xml", show+"slideMaster", d.master())
	links = relations{{"slideLayout", "../slideLayouts/slideLayout1.xml"}, {"theme", "../theme/theme1.xml"}}
	if len(d.logo) > 0 {
		links = append(links, relation{"image", "../media/logo.png"})
		files.add("ppt/media/logo.png", d.logo)
	}
	files.add("ppt/slideMasters/_rels/slideMaster1.xml.rels", links.bytes())
	part("ppt/slideLayouts/slideLayout1.xml", show+"slideLayout", d.layout())
	files.add("ppt/slideLayouts/_rels/slideLayout1.xml.rels", relations{{"slideMaster", "../slideMasters/slideMaster1.xml"}}.bytes())
	part("ppt/notesMasters/notesMaster1.xml", show+"notesMaster", notesMaster)
	files.add("ppt/notesMasters/_rels/notesMaster1.xml.rels", relations{{"theme", "../theme/theme2.xml"}}.bytes())
	for i, s := range d.slides {
		name := strconv.Itoa(i + 1)
		part("ppt/slides/slide"+name+".xml", show+"slide", s.xml(name))
		links = relations{{"slideLayout", "../slideLayouts/slideLayout1.xml"}, {"notesSlide", "../notesSlides/notesSlide" + name + ".xml"}}
		for _, chart := range s.charts {
			links = append(links, relation{"chart", fmt.Sprintf("../charts/chart%d.xml", chart+1)})
		}
		files.add("ppt/slides/_rels/slide"+name+".xml.rels", links.bytes())
		part("ppt/notesSlides/notesSlide"+name+".xml", show+"notesSlide", s.notesXML())
		files.add("ppt/notesSlides/_rels/notesSlide"+name+".xml.rels", relations{{"notesMaster", "../notesMasters/notesMaster1.xml"}, {"slide", "../slides/slide" + name + ".xml"}}.bytes())
	}
	for i, chart := range d.charts {
		name := strconv.Itoa(i + 1)
		drawn, sheet := chart.xml()
		part("ppt/charts/chart"+name+".xml", "officedocument.drawingml.chart", drawn)
		files.add("ppt/charts/_rels/chart"+name+".xml.rels", relations{{"package", "../embeddings/chart" + name + ".xlsx"}}.bytes())
		book, err := sheet.workbook(d.at)
		if err != nil {
			return nil, err
		}
		files.add("ppt/embeddings/chart"+name+".xlsx", book)
	}
	files.add("docProps/core.xml", []byte(head+`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:title>`+
		escaped(d.title)+`</dc:title><dc:creator>`+escaped(d.author)+`</dc:creator><dcterms:created xsi:type="dcterms:W3CDTF">`+d.at.Format(time.RFC3339)+`</dcterms:created></cp:coreProperties>`))
	files.add("_rels/.rels", []byte(head+`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="`+relationships+`/officeDocument" Target="ppt/presentation.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/></Relationships>`))
	files.first("[Content_Types].xml", []byte(head+`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="png" ContentType="image/png"/><Default Extension="xlsx" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"/><Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>`+types.String()+`</Types>`))

	return files.bytes()
}

func (d *Deck) presentation() string {
	out := &strings.Builder{}
	fmt.Fprintf(out, `<p:presentation%s saveSubsetFonts="1"><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:notesMasterIdLst><p:notesMasterId r:id="rId2"/></p:notesMasterIdLst><p:sldIdLst>`, spaces)
	for i := range d.slides {
		fmt.Fprintf(out, `<p:sldId id="%d" r:id="rId%d"/>`, 256+i, i+4)
	}
	fmt.Fprintf(out, `</p:sldIdLst><p:sldSz cx="%d" cy="%d"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`, emu(Width), emu(Height))

	return out.String()
}

func (t Theme) xml() string {
	out := &strings.Builder{}
	out.WriteString(`<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="Report"><a:themeElements><a:clrScheme name="Report">`)
	for _, color := range append([][2]string{{"dk1", t.Ink}, {"lt1", t.Paper}, {"dk2", t.Muted}, {"lt2", t.Tint}}, accents(t.Accents)...) {
		fmt.Fprintf(out, `<a:%s><a:srgbClr val="%s"/></a:%s>`, color[0], color[1], color[0])
	}
	font := `<a:latin typeface="` + escaped(t.Font) + `"/><a:ea typeface=""/><a:cs typeface=""/>`
	fill, line := `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`, `<a:ln w="9525"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln>`
	effect := `<a:effectStyle><a:effectLst/></a:effectStyle>`
	out.WriteString(`</a:clrScheme><a:fontScheme name="Report"><a:majorFont>` + font + `</a:majorFont><a:minorFont>` + font + `</a:minorFont></a:fontScheme><a:fmtScheme name="Report"><a:fillStyleLst>` +
		strings.Repeat(fill, 3) + `</a:fillStyleLst><a:lnStyleLst>` + strings.Repeat(line, 3) + `</a:lnStyleLst><a:effectStyleLst>` + strings.Repeat(effect, 3) + `</a:effectStyleLst><a:bgFillStyleLst>` + strings.Repeat(fill, 3) + `</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`)

	return out.String()
}

func accents(colors [6]string) [][2]string {
	named := [][2]string{}
	for i, color := range colors {
		named = append(named, [2]string{"accent" + strconv.Itoa(i+1), color})
	}

	return append(named, [2]string{"hlink", colors[0]}, [2]string{"folHlink", colors[0]})
}

// placeholder is a place the template decides about.
func placeholder(id int, name, attributes string, place Box, body, text string) string {
	at := ""
	if place != (Box{}) {
		at = place.xfrm("a")
	}

	if !strings.Contains(body, "<a:lstStyle") {
		body += `<a:lstStyle/>`
	}

	return fmt.Sprintf(`<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph %s/></p:nvPr></p:nvSpPr><p:spPr>%s</p:spPr><p:txBody>%s%s</p:txBody></p:sp>`, id, name, attributes, at, body, text)
}

// slideNumber is the field of a slide's number, with what it shows until a program works it out.
func slideNumber(shown string) string {
	return `<a:p><a:fld id="{B6F15528-21DE-4FAA-801E-634DDDAF4B2B}" type="slidenum"><a:rPr lang="en-GB"/><a:t>` + shown + `</a:t></a:fld><a:endParaRPr lang="en-GB"/></a:p>`
}

const (
	numberLook = `<a:lstStyle><a:lvl1pPr algn="r"><a:defRPr sz="1000"><a:solidFill><a:schemeClr val="tx2"/></a:solidFill></a:defRPr></a:lvl1pPr></a:lstStyle>`
	flatBody   = `<a:bodyPr lIns="0" tIns="0" rIns="0" bIns="0" anchor="%s"><a:normAutofit/></a:bodyPr>`
)

var (
	numberPlace = Box{Width - Edge - 60, Height - 32, 60, 14}
	// Source is the place of the line that says where a slide is from.
	Source = Box{Edge, Height - 32, Width - 2*Edge - 72, 14}
)

func (d *Deck) master() string {
	out := &strings.Builder{}
	fmt.Fprintf(out, `<p:sldMaster%s><p:cSld><p:bg><p:bgPr><a:solidFill><a:schemeClr val="bg1"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>%s`, spaces, noGroup)
	out.WriteString(placeholder(2, "Title", `type="title"`, Box{Edge, titleTop, d.TitleWide(), titleHigh}, fmt.Sprintf(flatBody, "t"), `<a:p><a:r><a:rPr lang="en-GB"/><a:t>Title</a:t></a:r></a:p>`))
	out.WriteString(placeholder(3, "Text", `type="body" idx="1"`, Box{Edge, titleTop + titleHigh + 8, Width - 2*Edge, 380}, fmt.Sprintf(flatBody, "t"), `<a:p><a:r><a:rPr lang="en-GB"/><a:t>Text</a:t></a:r></a:p>`))
	out.WriteString(placeholder(4, "Slide number", `type="sldNum" sz="quarter" idx="4"`, numberPlace, fmt.Sprintf(flatBody, "t")+numberLook, slideNumber("‹#›")))
	if len(d.logo) > 0 {
		fmt.Fprintf(out, `<p:pic><p:nvPicPr><p:cNvPr id="5" name="Logo" descr="%s"/><p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr><p:nvPr userDrawn="1"/></p:nvPicPr><p:blipFill><a:blip r:embed="rId3"/><a:stretch><a:fillRect/></a:stretch></p:blipFill><p:spPr>%s<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:pic>`,
			escaped(d.author), Box{Width - Edge - d.logoAcross, 26, d.logoAcross, logoHigh}.xfrm("a"))
	}
	level := func(size int, bold, align, color, font string) string {
		return fmt.Sprintf(`<a:lvl1pPr algn="%s"><a:lnSpc><a:spcPct val="100000"/></a:lnSpc><a:spcBef><a:spcPts val="0"/></a:spcBef><a:buNone/><a:defRPr sz="%d" b="%s"><a:solidFill><a:schemeClr val="%s"/></a:solidFill><a:latin typeface="+%s-lt"/><a:ea typeface="+%s-ea"/><a:cs typeface="+%s-cs"/></a:defRPr></a:lvl1pPr>`, align, size, bold, color, font, font, font)
	}
	fmt.Fprintf(out, `</p:spTree></p:cSld><p:clrMap %s/><p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst><p:txStyles><p:titleStyle>%s</p:titleStyle><p:bodyStyle>%s</p:bodyStyle><p:otherStyle>%s</p:otherStyle></p:txStyles></p:sldMaster>`,
		colorMap, level(TitleSize*100, "1", "l", "tx1", "mj"), level(1600, "0", "l", "tx1", "mn"), level(1200, "0", "l", "tx1", "mn"))

	return out.String()
}

// TitleSize is the size of a title, in points.
const TitleSize = 24

func (d *Deck) layout() string {
	return fmt.Sprintf(`<p:sldLayout%s type="titleOnly" preserve="1"><p:cSld name="Title only"><p:spTree>%s%s%s</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sldLayout>`, spaces, noGroup,
		placeholder(2, "Title", `type="title"`, Box{}, `<a:bodyPr/>`, `<a:p><a:r><a:rPr lang="en-GB"/><a:t>Title</a:t></a:r></a:p>`),
		placeholder(3, "Slide number", `type="sldNum" sz="quarter" idx="10"`, Box{}, `<a:bodyPr/>`, slideNumber("‹#›")))
}

const notesMaster = `<p:notesMaster` + spaces + `><p:cSld><p:bg><p:bgPr><a:solidFill><a:schemeClr val="bg1"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>` + noGroup +
	`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg" idx="2"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="685800" y="1143000"/><a:ext cx="5486400" cy="3086100"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:sp>` +
	`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="body" sz="quarter" idx="3"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="685800" y="4400550"/><a:ext cx="5486400" cy="3600450"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="en-GB"/><a:t>Notes</a:t></a:r></a:p></p:txBody></p:sp>` +
	`</p:spTree></p:cSld><p:clrMap ` + colorMap + `/><p:notesStyle><a:lvl1pPr><a:defRPr sz="1200"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill><a:latin typeface="+mn-lt"/></a:defRPr></a:lvl1pPr></p:notesStyle></p:notesMaster>`

/* ------------------------------------------------------------------- files */

type relation struct{ kind, target string }

// relations have the ids rId1, rId2 and on.
type relations []relation

func (r relations) bytes() []byte {
	out := &strings.Builder{}
	out.WriteString(head + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i, one := range r {
		fmt.Fprintf(out, `<Relationship Id="rId%d" Type="%s/%s" Target="%s"/>`, i+1, relationships, one.kind, one.target)
	}
	out.WriteString(`</Relationships>`)

	return []byte(out.String())
}

type entry struct {
	path    string
	content []byte
}

type archive struct {
	at      time.Time
	entries []entry
}

func newArchive(at time.Time) *archive { return &archive{at: at} }

func (a *archive) add(path string, content []byte) {
	a.entries = append(a.entries, entry{path, content})
}

// first adds what a reader looks for at the start.
func (a *archive) first(path string, content []byte) {
	a.entries = append([]entry{{path, content}}, a.entries...)
}

func (a *archive) bytes() ([]byte, error) {
	var out bytes.Buffer
	file := zip.NewWriter(&out)
	for _, one := range a.entries {
		into, err := file.CreateHeader(&zip.FileHeader{Name: one.path, Method: zip.Deflate, Modified: a.at})
		if err != nil {
			return nil, err
		}
		if _, err := into.Write(one.content); err != nil {
			return nil, err
		}
	}
	if err := file.Close(); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// escaped is a text inside a tag or an attribute. What XML cannot hold is replaced.
func escaped(text string) string {
	var out strings.Builder
	// A strings.Builder does not fail.
	_ = xml.EscapeText(&out, []byte(text))

	return out.String()
}

// emu is a length in the format's own unit, of which a point has 12,700.
func emu(points float64) int64 { return int64(math.Round(points * 12700)) }
