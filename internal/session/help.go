// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

import (
	_ "embed" // for the go:embed directive below
	"fmt"
	"strings"
)

// helpSource is help/help.txt, compiled into the binary with go:embed, so
// help needs no file beside the server (§9.3: help text is not world
// content).
//
//go:embed help/help.txt
var helpSource string

// helpTopics maps each topic name and alias, in lower case, to its text.
var helpTopics = parseHelp(helpSource)

// parseHelp splits the help file at its "== name alias ... ==" lines.
func parseHelp(src string) map[string]string {
	topics := map[string]string{}
	var names []string
	var body []string
	flush := func() {
		text := strings.TrimSpace(strings.Join(body, "\n"))
		for _, n := range names {
			topics[n] = text
		}
		body = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "== ") && strings.HasSuffix(line, " ==") {
			flush()
			names = strings.Fields(strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(line, "== "), " ==")))
			continue
		}
		body = append(body, line)
	}
	flush()
	return topics
}

// helpText is what "help <topic>" shows: the index with no topic, the
// topic, or a note that there is none.
func helpText(topic string) string {
	t := strings.ToLower(strings.TrimSpace(topic))
	if t == "" {
		t = "index"
	}
	if text, ok := helpTopics[t]; ok {
		return text
	}
	if text, ok := helpTopics["@"+t]; ok {
		return text
	}
	return fmt.Sprintf("There is no help on %q. Type \"help\" for the list of topics.", topic)
}
