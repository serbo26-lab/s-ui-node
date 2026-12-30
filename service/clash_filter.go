package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
)

// MatchClashNames applies the same regexp2 filters at template save and subscription time.
func MatchClashNames(all []string, filter string) ([]string, error) {
	if filter == "" {
		return all, nil
	}
	var filters []*regexp2.Regexp
	for _, part := range strings.Split(filter, "`") {
		re, err := regexp2.Compile(part, regexp2.None)
		if err != nil {
			return nil, fmt.Errorf("invalid Mihomo group filter: %w", err)
		}
		re.MatchTimeout = 50 * time.Millisecond
		filters = append(filters, re)
	}
	return matchingProxyNames(all, filters)
}

func matchingProxyNames(all []string, filters []*regexp2.Regexp) ([]string, error) {
	var names []string
	for _, name := range all {
		for _, re := range filters {
			matched, err := re.MatchString(name)
			if err != nil {
				return nil, fmt.Errorf("Mihomo group filter failed: %w", err)
			}
			if matched {
				names = append(names, name)
				break
			}
		}
	}
	return names, nil
}
