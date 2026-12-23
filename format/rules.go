package format

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// switchable lists the rules that can be turned off, by their names in
// rules.md. a rule that is off leaves what it changes as the author wrote it.
// layout rules are always on, since every statement is printed from its
// parse tree and has to be laid out somehow.
var switchable = []string{
	"keyword-case",
	"identifier-case",
	"function-and-type-case",
	"literal-case",
	"quoting",
	"commas",
	"set-operations",
	"alignment",
	"comments",
	"casts",
	"operators",
	"join-keywords",
	"aliases",
	"type-names",
	"statement-separation",
	"stray-commas",
	"missing-semicolons",
}

// SwitchableRules returns the names of the rules that can be turned off
func SwitchableRules() []string {
	return slices.Clone(switchable)
}

// off reports whether a rule is turned off: it is missing from Enable, or
// listed in Disable
func (opts Options) off(rule string) bool {
	if opts.Enable != nil {
		return !slices.Contains(opts.Enable, rule)
	}
	return slices.Contains(opts.Disable, rule)
}

// SelectRules replaces the rule selection: only the rules in enable are on,
// or, when enable is nil, every rule except those in disable
func (opts Options) SelectRules(enable, disable []string) Options {
	opts.Enable = slices.Clone(enable)
	opts.Disable = slices.Clone(disable)
	return opts
}

// withRules applies the rules that are off to the settings that do the same thing
func (opts Options) withRules() Options {
	if opts.off("commas") {
		opts.Commas = "keep"
	}
	if opts.off("set-operations") {
		opts.BlankLinesAroundSetOperators = false
	}
	if opts.off("alignment") {
		opts.Align = false
	}
	if opts.off("comments") {
		opts.KeepComments = true
	}
	return opts
}

func validateRules(opts Options) error {
	if opts.Enable != nil && opts.Disable != nil {
		return fmt.Errorf("enable and disable cannot be used together")
	}
	for _, rule := range append(slices.Clone(opts.Enable), opts.Disable...) {
		if !slices.Contains(switchable, rule) {
			return fmt.Errorf("%q is not a rule that can be turned off; those are %v", rule, switchable)
		}
	}
	return nil
}

// selectsRules reports whether json sets enable or disable, which replaces
// the rule selection of the settings below it
// learn: decoding into map[string]json.RawMessage reads only the top-level keys and leaves each
// learn: value undecoded, which is enough to see which settings a file names.
func selectsRules(data []byte) bool {
	var keys map[string]json.RawMessage
	if json.NewDecoder(bytes.NewReader(data)).Decode(&keys) != nil {
		return false
	}
	_, enable := keys["enable"]
	_, disable := keys["disable"]
	return enable || disable
}
