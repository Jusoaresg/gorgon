package filter

import (
	"fmt"
	"strings"
)

// ExpandQuery expands a search pattern into a literal query string for a
// single name. Unlike Compile, the output is plain text used to build
// Prowlarr queries, so there is no regex escaping and {alias} is replaced by
// exactly the given name.
func ExpandQuery(pattern string, ctx Context, name string) (string, error) {
	var sb strings.Builder

	index := 0
	for _, match := range placeholderRe.FindAllStringSubmatchIndex(pattern, -1) {
		start, end := match[0], match[1]
		if start > index {
			sb.WriteString(pattern[index:start])
		}

		ph := pattern[match[2]:match[3]]

		spec := ""
		if match[4] != -1 {
			spec = pattern[match[4]:match[5]]
		}

		switch ph {
		case "alias":
			if spec != "" {
				return "", fmt.Errorf("unsupported format specifier %q for {alias}", spec)
			}
			if name == "" {
				return "", fmt.Errorf("{alias} used but no name provided")
			}
			sb.WriteString(name)
		case "show":
			if spec != "" {
				return "", fmt.Errorf("unsupported format specifier %q for {show}", spec)
			}
			sb.WriteString(ctx.Show)
		case "season":
			formatted, err := formatNumberSpec(ctx.Season, spec, "season")
			if err != nil {
				return "", err
			}
			sb.WriteString(formatted)
		case "part":
			if ctx.Part <= 0 {
				return "", ErrPartNotSet
			}
			formatted, err := formatNumberSpec(ctx.Part, spec, "part")
			if err != nil {
				return "", err
			}
			sb.WriteString(formatted)
		case "episode", "ep":
			formatted, err := formatNumberSpec(ctx.Episode, spec, ph)
			if err != nil {
				return "", err
			}
			sb.WriteString(formatted)
		case "absolute":
			return "", fmt.Errorf("placeholder {absolute} is reserved but not implemented yet")
		default:
			return "", fmt.Errorf("unknown placeholder {%s}", ph)
		}

		index = end
	}

	if index < len(pattern) {
		sb.WriteString(pattern[index:])
	}

	return sb.String(), nil
}
