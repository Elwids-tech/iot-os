package php

import "strings"

// Basename is PHP's basename: the part after the last slash, trailing slashes ignored.
func Basename(name string) string {
	name = strings.TrimRight(name, "/")
	if at := strings.LastIndex(name, "/"); at >= 0 {
		name = name[at+1:]
	}

	return name
}
