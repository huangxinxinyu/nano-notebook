package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// DeepSeek V4 sometimes returns its native tool-call markup (DSML) as message
// text instead of as tool_calls. On 2026-12-02, 79 of 2,771 DeepSeek
// responses through Bifrost did so, every one a whole message made of a
// single block and every one sent when the request offered no tools:
//
//	<｜DSML｜tool_calls>
//	<｜DSML｜invoke name="read_url">
//	<｜DSML｜parameter name="url" string="true">https://…</｜DSML｜parameter>
//	</｜DSML｜invoke>
//	</｜DSML｜tool_calls>
//
// The marker is written with one or two full-width bars on each side.
// string="true" marks a raw string value; otherwise the value is JSON.
var (
	dsmlBlock     = regexp.MustCompile(`(?s)^<｜+DSML｜+tool_calls>(.*)</｜+DSML｜+tool_calls>$`)
	dsmlInvoke    = regexp.MustCompile(`(?s)<｜+DSML｜+invoke name="([^"]+)">(.*?)</｜+DSML｜+invoke>`)
	dsmlParameter = regexp.MustCompile(`(?s)<｜+DSML｜+parameter name="([^"]+)"(?: string="(true|false)")?>(.*?)</｜+DSML｜+parameter>`)
)

// leakedDSMLToolCalls reads a message whose whole text is a DSML tool-call
// block. ok is false when the text is not such a block; err is set when it
// is one but cannot be read as tool calls.
func leakedDSMLToolCalls(content string) (actions []ActionProposal, ok bool, err error) {
	block := dsmlBlock.FindStringSubmatch(strings.TrimSpace(content))
	if block == nil {
		return nil, false, nil
	}
	invokes := dsmlInvoke.FindAllStringSubmatch(block[1], -1)
	if len(invokes) == 0 {
		return nil, true, fmt.Errorf("the reply was a tool-call block written as text with no readable call; make tool calls through the tools interface")
	}
	actions = make([]ActionProposal, 0, len(invokes))
	for _, invoke := range invokes {
		name := strings.TrimSpace(invoke[1])
		input := map[string]json.RawMessage{}
		for _, parameter := range dsmlParameter.FindAllStringSubmatch(invoke[2], -1) {
			key, value := parameter[1], parameter[3]
			if parameter[2] == "true" {
				input[key] = dsmlJSON(value)
				continue
			}
			var compact bytes.Buffer
			if json.Compact(&compact, []byte(strings.TrimSpace(value))) != nil {
				return nil, true, fmt.Errorf("parameter %s of %s, written as text tool-call markup, is not JSON; %s", key, name, strictJSONArgumentsHint)
			}
			input[key] = json.RawMessage(compact.Bytes())
		}
		actions = append(actions, ActionProposal{Name: name, Input: dsmlJSON(input)})
	}
	return actions, true, nil
}

// dsmlJSON encodes without HTML escaping, so a URL keeps its & as written.
func dsmlJSON(value any) json.RawMessage {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return json.RawMessage(bytes.TrimSpace(buffer.Bytes()))
}
