package finfo

// isJSON is is_json.c's json_parse at the top: 1 for JSON whose top holds an object or
// an array, 2 for newline-delimited JSON, 0 otherwise. Its leniencies are kept: a comma
// may end an array or object, and a constant cut short by the end still counts.
func isJSON(content []byte) int {
	p := jsonParser{content: content}
	at := 0

	return p.parse(&at, 0)
}

type jsonParser struct {
	content []byte
	// objects and arrays are how many of each were read whole.
	objects, arrays int
}

func jsonSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t'
}

func jsonDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func jsonHex(c byte) bool {
	return jsonDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func (p *jsonParser) skipSpace(at int) int {
	for at < len(p.content) && jsonSpace(p.content[at]) {
		at++
	}

	return at
}

// parse reads one value; at the top it answers as isJSON, below it 1 or 0.
func (p *jsonParser) parse(position *int, level int) int {
	end := len(p.content)
	start := p.skipSpace(*position)
	at := start
	read := false
	if at != end {
		// json_parse stops recursing here.
		if level > 500 {
			return 0
		}
		c := p.content[at]
		at++
		switch c {
		case '"':
			read = p.parseString(&at)
		case '[':
			read = p.parseArray(&at, level+1)
		case '{':
			read = p.parseObject(&at, level+1)
			if read {
				p.objects++
			}
		case 't':
			read = p.parseConstant(&at, "true")
		case 'f':
			read = p.parseConstant(&at, "false")
		case 'n':
			read = p.parseConstant(&at, "null")
		default:
			at--
			read = p.parseNumber(&at)
		}
		at = p.skipSpace(at)
	}
	*position = at
	if level != 0 {
		if read {
			return 1
		}

		return 0
	}
	if !read {
		return 0
	}
	if at == end {
		if p.arrays != 0 || p.objects != 0 {
			return 1
		}

		return 0
	}
	// A second value like the first: newline-delimited, counted with both.
	if p.content[start] == p.content[at] && p.parse(&at, 1) == 1 && (p.arrays != 0 || p.objects != 0) {
		return 2
	}

	return 0
}

func (p *jsonParser) parseString(position *int) bool {
	end := len(p.content)
	at := *position
	defer func() { *position = at }()
	for at < end {
		c := p.content[at]
		at++
		switch c {
		case 0:
			return false
		case '\\':
			if at == end {
				return false
			}
			escaped := p.content[at]
			at++
			switch escaped {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				continue
			case 'u':
				if end-at < 4 {
					at = end

					return false
				}
				for range 4 {
					digit := p.content[at]
					at++
					if !jsonHex(digit) {
						return false
					}
				}

				continue
			default:
				return false
			}
		case '"':
			return true
		}
	}

	return false
}

func (p *jsonParser) parseArray(position *int, level int) bool {
	end := len(p.content)
	at := *position
	for at < end {
		at = p.skipSpace(at)
		if at == end {
			break
		}
		if p.content[at] != ']' {
			if p.parse(&at, level+1) == 0 || at == end {
				break
			}
			if p.content[at] == ',' {
				at++

				continue
			}
			if p.content[at] != ']' {
				break
			}
		}
		p.arrays++
		*position = at + 1

		return true
	}
	*position = at

	return false
}

func (p *jsonParser) parseObject(position *int, level int) bool {
	end := len(p.content)
	at := *position
	defer func() { *position = at }()
	for at < end {
		at = p.skipSpace(at)
		if at == end {
			return false
		}
		if p.content[at] == '}' {
			at++

			return true
		}
		c := p.content[at]
		at++
		if c != '"' || !p.parseString(&at) {
			return false
		}
		at = p.skipSpace(at)
		if at == end {
			return false
		}
		c = p.content[at]
		at++
		if c != ':' || p.parse(&at, level+1) == 0 || at == end {
			return false
		}
		c = p.content[at]
		at++
		switch c {
		case ',':
			continue
		case '}':
			return true
		default:
			return false
		}
	}

	return false
}

func (p *jsonParser) parseNumber(position *int) bool {
	end := len(p.content)
	at := *position
	if at == end {
		return false
	}
	defer func() { *position = at }()
	got := false
	if p.content[at] == '-' {
		at++
	}
	for ; at < end && jsonDigit(p.content[at]); at++ {
		got = true
	}
	if at == end {
		return got
	}
	if p.content[at] == '.' {
		at++
	}
	for ; at < end && jsonDigit(p.content[at]); at++ {
		got = true
	}
	if at == end {
		return got
	}
	if got && (p.content[at] == 'e' || p.content[at] == 'E') {
		at++
		got = false
		if at == end {
			return got
		}
		if p.content[at] == '+' || p.content[at] == '-' {
			at++
		}
		for ; at < end && jsonDigit(p.content[at]); at++ {
			got = true
		}
	}

	return got
}

// parseConstant is json_parse_const: the first letter is read, the rest are compared
// while there are bytes, and the position moves past the word or to the end.
func (p *jsonParser) parseConstant(position *int, word string) bool {
	end := len(p.content)
	at := *position
	*position = min(at+len(word)-1, end)
	for k := 1; at < end && k < len(word); k++ {
		c := p.content[at]
		at++
		if c != word[k] {
			return false
		}
	}

	return true
}
