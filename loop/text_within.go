package loop

import (
	"fmt"
	"strings"
)

func itemsWithin(byteLimit int, items []string, separator string) string {
	byteCount := 0
	for index, item := range items {
		byteCount += len(item) + len(separator)
		if byteCount > byteLimit {
			return strings.Join(append(append([]string{}, items[:index]...), fmt.Sprintf("and %d more", len(items)-index)), separator)
		}
	}
	return strings.Join(items, separator)
}
