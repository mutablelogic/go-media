package schema

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// parser reads filter graph text into a graph
type parser struct {
	text  string
	pos   int
	graph *Graph
	links []Link          // From labels, in the order they're made
	joins []join          // From chains, in the order they're made
	outs  map[string]Pad  // Outputs whose label isn't on an input yet
	ins   map[string]Pad  // Inputs whose label isn't on an output yet
	names map[string]bool // Nodes of the filters read so far
	named map[string]bool // The graph's nodes, and those the text names with "@"
	pads  PadsFunc        // How many pads a filter has, or nil when it isn't known
	from  func(Pad) Pad   // The output pad a link is from, or nil when it's as it is
}

// join is where a chain links a filter to the next: each output pad without a
// label or link to an input pad without one. Which those are is known once
// all the text is read, as a label after it may name one of the pads.
type join struct {
	at       int // How many links from labels come before it
	from, to string
	fromPad  int // The first output pad without a label
	toPad    int // The first input pad without a label
	outputs  int // How many output pads there are, or -1 when it isn't known
	inputs   int // How many input pads there are, or -1 when it isn't known
}

// PadsFunc returns how many input and output pads a filter node has, or an
// error when it isn't valid
type PadsFunc func(node Node) (inputs, outputs int, err error)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	whitespace = " \n\t\r"
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Parse adds the filters in text, in FFmpeg's filter graph syntax, and the
// links between them, to the graph: all of them, or none, when there's an
// error.
//
// A filter is named with "@", as in "scale@small=640:-2", or is given a
// name from its filter, such as "scale0". A label of the form "node:pad"
// links to a node in the graph: on a filter's input, from the node's
// output pad, as in "[cam:0]", and on a filter's output, to the node's
// input pad, as in "[out:0]". Other labels link the text's own filters,
// as in FFmpeg: a label may be used again once it's linked two pads, and one
// which is only on one pad leaves it unlinked.
//
// Two labels on their own, as in "[cam:1][out:1]", link the first's output
// pad to the second's input pad, as a "null" or "anull" filter would.
//
// How many pads a filter has isn't known here, so a chain links one output
// pad of each filter to the next: in "split,hstack", FFmpeg links both of
// split's, and here the second needs labels, as in "split[a][b];[a][b]hstack".
// ParseFunc links them all. Options for the whole graph, as in
// "sws_flags=bilinear;", are an error.
func (g *Graph) Parse(text string) error {
	return g.ParseFunc(text, nil, nil)
}

// ParseFunc is Parse, with a function which returns how many pads a filter
// has. A chain then links filters as FFmpeg does: each output pad without a
// label, to the next filter's first input pad which has no label or link.
// Pads which are left over aren't linked, and more labels than a filter has
// pads is an error.
//
// The second function returns the output pad which a link is from, for a pad
// which has another name, such as a source's "v", before the link is compared
// with the others. Either function may be nil.
func (g *Graph) ParseFunc(text string, pads PadsFunc, from func(Pad) Pad) error {
	clone := g.Clone()
	nodes, links := len(clone.Nodes), len(clone.Links)
	p := &parser{
		text:  text,
		graph: clone,
		outs:  make(map[string]Pad),
		ins:   make(map[string]Pad),
		names: make(map[string]bool),
		named: namedNodes(text),
		pads:  pads,
		from:  from,
	}
	for _, n := range clone.Nodes {
		p.named[n.Name] = true
	}
	if err := p.parse(); err != nil {
		return err
	}

	// Add what the text adds, keeping the graph's own nodes
	g.Nodes = append(g.Nodes, clone.Nodes[nodes:]...)
	g.Links = append(g.Links, clone.Links[links:]...)
	return nil
}

// Text returns the graph as text, which Parse reads as the same graph: a
// filter for each filter node, named with "@", and a pair of labels for
// each link between a source and a target. The graph is validated first.
func (g *Graph) Text() (string, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}

	var result []string
	for _, n := range g.Nodes {
		if n.Type == NodeFilter {
			result = append(result, g.filterText(n))
		}
	}
	for _, link := range g.Links {
		if g.Node(link.From.Node).Type != NodeFilter && g.Node(link.To.Node).Type != NodeFilter {
			result = append(result, "["+link.From.String()+"]["+link.To.String()+"]")
		}
	}
	return strings.Join(result, ";"), nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - PARSE

func (p *parser) parse() error {
	p.skipSpace()
	if strings.HasPrefix(p.text[p.pos:], "sws_flags=") {
		return p.errorf("sws_flags for the whole graph isn't supported: set a scale filter's flags")
	}
	for {
		p.skipSpace()
		if p.eof() {
			break
		}
		if err := p.chain(); err != nil {
			return err
		}
		p.skipSpace()
		if p.eof() {
			break
		} else if p.peek() != ';' {
			return p.errorf("expected \";\"")
		}
		p.pos++
	}

	// Link the pads, now every filter is known. Cycles are checked once,
	// for all the links.
	for _, link := range p.allLinks() {
		if slices.Contains(p.graph.Links, link) {
			continue
		} else if err := p.graph.checkLink(link); err != nil {
			return err
		}
		p.graph.Links = append(p.graph.Links, link)
	}
	if node := p.graph.cycle(); node != "" {
		return gomedia.ErrBadParameter.Withf("%s: its links make a cycle", node)
	}
	return nil
}

// allLinks returns the links from labels, with those from chains, which link
// the pads that are left, where they were made
func (p *parser) allLinks() []Link {
	linked := make(map[Pad]bool) // Of either direction, by node, as "out" or "in"
	key := func(direction string, pad Pad) Pad { return Pad{Node: direction + ":" + pad.Node, Pad: pad.Pad} }
	for i := range p.links {
		link := &p.links[i]
		if p.from != nil {
			link.From = p.from(link.From)
		}
		linked[key("out", link.From)], linked[key("in", link.To)] = true, true
	}

	// The next pad which isn't linked, from an index
	next := func(direction, node string, index, count int) (int, bool) {
		for ; count < 0 || index < count; index++ {
			if !linked[key(direction, NewPad(node, index))] {
				return index, true
			}
		}
		return index, false
	}

	result := make([]Link, 0, len(p.links)+len(p.joins))
	at := 0
	for _, j := range p.joins {
		result = append(result, p.links[at:j.at]...)
		at = j.at
		for {
			from, ok := next("out", j.from, j.fromPad, j.outputs)
			if !ok {
				break
			}
			to, ok := next("in", j.to, j.toPad, j.inputs)
			if !ok {
				break
			}
			link := Link{From: NewPad(j.from, from), To: NewPad(j.to, to)}
			linked[key("out", link.From)], linked[key("in", link.To)] = true, true
			result = append(result, link)
			if j.outputs < 0 || j.inputs < 0 {
				break // One link, when how many there are isn't known
			}
		}
	}
	return append(result, p.links[at:]...)
}

// chain reads filters separated by ",", each of whose output pads without a
// label are linked to the next filter's input pads without one
func (p *parser) chain() error {
	var prev *join // From the previous filter
	for first := true; ; first = false {
		ins, err := p.labels()
		if err != nil {
			return err
		}
		start := p.pos
		name := p.token("=,;[")

		// Two labels on their own link two pads
		if name == "" {
			p.skipSpace()
			if !first || len(ins) != 2 || !(p.eof() || p.peek() == ';') {
				return p.errorf("expected a filter")
			}
			from, err := ParsePad(ins[0])
			if err != nil {
				return p.errorf("%v", err)
			}
			to, err := ParsePad(ins[1])
			if err != nil {
				return p.errorf("%v", err)
			}
			p.links = append(p.links, Link{From: from, To: to})
			return nil
		}

		// The filter, and its node's name
		filter, node, named := strings.Cut(name, "@")
		if !named {
			node = p.name(filter)
		} else if p.names[node] {
			p.pos = start
			return p.errorf("%s: more than one filter has the name", node)
		}
		p.names[node] = true

		// Its options, and labels on its outputs
		var opts []Option
		if !p.eof() && p.peek() == '=' {
			p.pos++
			if opts, err = parseOptions(p.token("[],;")); err != nil {
				return p.errorf("%s: %v", node, err)
			}
		}
		outs, err := p.labels()
		if err != nil {
			return err
		}
		added, err := p.graph.Add(NewFilter(node, filter, opts...))
		if err != nil {
			p.pos = start
			return p.errorf("%v", err)
		}

		// How many pads it has
		inputs, outputs := -1, -1
		if p.pads != nil {
			if inputs, outputs, err = p.pads(*added); err != nil {
				p.pos = start
				return p.errorf("%w", err)
			} else if len(ins) > inputs {
				p.pos = start
				return p.errorf("%s: %d labels for %d input pads", node, len(ins), inputs)
			} else if len(outs) > outputs {
				p.pos = start
				return p.errorf("%s: %d labels for %d output pads", node, len(outs), outputs)
			}
		}

		// Labelled inputs come first, then the inputs linked in the chain,
		// as FFmpeg links them
		for i, label := range ins {
			if err := p.input(label, NewPad(node, i)); err != nil {
				return err
			}
		}
		if prev != nil {
			prev.at, prev.to, prev.toPad, prev.inputs = len(p.links), node, len(ins), inputs
			p.joins = append(p.joins, *prev)
		}
		for i, label := range outs {
			if err := p.output(label, NewPad(node, i)); err != nil {
				return err
			}
		}

		// The other output pads are linked to the next filter in the chain
		p.skipSpace()
		if p.eof() || p.peek() != ',' {
			return nil
		}
		p.pos++
		prev = &join{from: node, fromPad: len(outs), outputs: outputs}
	}
}

// labels reads labels, as in "[in][cam:0]"
func (p *parser) labels() ([]string, error) {
	var result []string
	for {
		p.skipSpace()
		if p.eof() || p.peek() != '[' {
			return result, nil
		}
		p.pos++
		label := p.token("]")
		if p.eof() || p.peek() != ']' {
			return nil, p.errorf("expected \"]\"")
		} else if label == "" {
			return nil, p.errorf("empty label")
		}
		p.pos++
		result = append(result, label)
	}
}

// input links a label on an input pad. A label of the text's own links it
// to the output which has it, and can then be used again.
func (p *parser) input(label string, to Pad) error {
	if strings.Contains(label, ":") {
		from, err := ParsePad(label)
		if err != nil {
			return p.errorf("%v", err)
		}
		p.links = append(p.links, Link{From: from, To: to})
	} else if from, exists := p.outs[label]; exists {
		delete(p.outs, label)
		p.links = append(p.links, Link{From: from, To: to})
	} else if _, exists := p.ins[label]; exists {
		return p.errorf("label %q is on more than one input", label)
	} else {
		p.ins[label] = to
	}
	return nil
}

// output links a label on an output pad, as input does
func (p *parser) output(label string, from Pad) error {
	if strings.Contains(label, ":") {
		to, err := ParsePad(label)
		if err != nil {
			return p.errorf("%v", err)
		}
		p.links = append(p.links, Link{From: from, To: to})
	} else if to, exists := p.ins[label]; exists {
		delete(p.ins, label)
		p.links = append(p.links, Link{From: from, To: to})
	} else if _, exists := p.outs[label]; exists {
		return p.errorf("label %q is on more than one output", label)
	} else {
		p.outs[label] = from
	}
	return nil
}

// name returns a name for a filter's node, which no node has, and which
// isn't named in the text: the filter's name and the first number which
// makes it so
func (p *parser) name(filter string) string {
	for i := 0; ; i++ {
		name := filter + strconv.Itoa(i)
		if !p.named[name] && !p.names[name] {
			return name
		}
	}
}

func (p *parser) token(term string) string {
	token, pos := getToken(p.text, p.pos, term)
	p.pos = pos
	return token
}

func (p *parser) skipSpace() {
	for !p.eof() && strings.IndexByte(whitespace, p.peek()) >= 0 {
		p.pos++
	}
}

func (p *parser) eof() bool {
	return p.pos >= len(p.text)
}

func (p *parser) peek() byte {
	return p.text[p.pos]
}

func (p *parser) errorf(format string, args ...any) error {
	return fmt.Errorf("%w: graph text, at %d: %w", gomedia.ErrBadParameter, p.pos, fmt.Errorf(format, args...))
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - TEXT

// filterText returns a filter node as text: labels for its inputs, the
// filter, named with "@", its options, and labels for its outputs. A
// filter's output to a filter has the label "node.pad", which the other
// filter's input has too; and a pad which isn't linked has a label
// which no other pad has, so the pads after it keep their indexes.
func (g *Graph) filterText(n *Node) string {
	var b strings.Builder

	// Inputs, by index
	ins := g.padLinks(n.Name, func(l Link) Pad { return l.To })
	for i, link := range ins {
		switch {
		case link == nil:
			fmt.Fprintf(&b, "[%s.in%d]", n.Name, i)
		case g.Node(link.From.Node).Type == NodeFilter:
			fmt.Fprintf(&b, "[%s.%s]", link.From.Node, link.From.Pad)
		default:
			fmt.Fprintf(&b, "[%s]", link.From)
		}
	}

	// The filter, and its options
	b.WriteString(n.Filter + "@" + n.Name)
	if len(n.Options) > 0 {
		b.WriteString("=" + escape(optionsText(n.Options), "[],;"))
	}

	// Outputs, by index
	outs := g.padLinks(n.Name, func(l Link) Pad { return l.From })
	for i, link := range outs {
		if link != nil && g.Node(link.To.Node).Type == NodeTarget {
			fmt.Fprintf(&b, "[%s]", link.To)
		} else {
			fmt.Fprintf(&b, "[%s.%d]", n.Name, i)
		}
	}

	return b.String()
}

// padLinks returns the links to a node's input pads, or from its output
// pads, by pad index, with nil for a pad which isn't linked
func (g *Graph) padLinks(node string, pad func(Link) Pad) []*Link {
	var result []*Link
	for i := range g.Links {
		p := pad(g.Links[i])
		if p.Node != node {
			continue
		}
		index, _ := p.Index()
		if index >= len(result) {
			result = append(result, make([]*Link, index+1-len(result))...)
		}
		result[index] = &g.Links[i]
	}
	return result
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// namedNodes returns the names given to filters with "@" in text
func namedNodes(text string) map[string]bool {
	result := make(map[string]bool)
	p := &parser{text: text}
	for !p.eof() {
		if _, node, ok := strings.Cut(p.token("=,;["), "@"); ok {
			result[node] = true
		}
		if p.eof() {
			break
		}
		switch p.peek() {
		case '=':
			p.pos++
			p.token("[],;")
		case '[':
			p.pos++
			p.token("]")
			p.pos++
		default:
			p.pos++
		}
	}
	return result
}

// parseOptions reads a filter's options, as "key=value" or a value on its
// own, separated by ":", as FFmpeg does, with whitespace around the key
// left out
func parseOptions(text string) ([]Option, error) {
	var result []Option
	for pos := 0; pos < len(text); {
		// A key, if there's one, then "="
		var opt Option
		if key, _, ok := strings.Cut(text[pos:], "="); ok {
			if name := strings.Trim(key, whitespace); validOption(name) {
				opt.Name = name
				pos += len(key) + 1
			}
		}

		// The value
		opt.Value, pos = getToken(text, pos, ":")
		result = append(result, opt)
		if pos < len(text) {
			pos++ // The ":"
		}
	}

	// Options given by their position come first
	for i := 1; i < len(result); i++ {
		if result[i].Name == "" && result[i-1].Name != "" {
			return nil, fmt.Errorf("option %d has no name, but follows one which has", i)
		}
	}
	return result, nil
}

// optionsText returns a filter's options as text, which parseOptions reads.
// An empty value given by its position is written as quotes, as it's
// otherwise left out when it's the last.
func optionsText(opts []Option) string {
	result := make([]string, 0, len(opts))
	for _, opt := range opts {
		if opt.Name == "" && opt.Value == "" {
			result = append(result, "''")
		} else if opt.Name == "" {
			result = append(result, escape(opt.Value, ":="))
		} else {
			result = append(result, opt.Name+"="+escape(opt.Value, ":"))
		}
	}
	return strings.Join(result, ":")
}

// getToken returns the text from pos up to one of the term characters, as
// FFmpeg's av_get_token does: whitespace before it, and after it, is left
// out, a character after "\" is the character, and text in quotes is the
// text. It returns the position after the token.
func getToken(text string, pos int, term string) (string, int) {
	for pos < len(text) && strings.IndexByte(whitespace, text[pos]) >= 0 {
		pos++
	}
	var token []byte
	end := 0 // The end of what's escaped or quoted, which is kept
	for pos < len(text) && strings.IndexByte(term, text[pos]) < 0 {
		c := text[pos]
		pos++
		switch {
		case c == '\\' && pos < len(text):
			token = append(token, text[pos])
			pos++
			end = len(token)
		case c == '\'':
			for pos < len(text) && text[pos] != '\'' {
				token = append(token, text[pos])
				pos++
			}
			if pos < len(text) {
				pos++
				end = len(token)
			}
		default:
			token = append(token, c)
		}
	}
	for len(token) > end && strings.IndexByte(whitespace, token[len(token)-1]) >= 0 {
		token = token[:len(token)-1]
	}
	return string(token), pos
}

// escape returns text with "\" before each special character, "\" and "'",
// and whitespace at its start or end, which getToken reads as the text
func escape(text, special string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if strings.IndexByte(special, c) >= 0 || c == '\\' || c == '\'' ||
			(strings.IndexByte(whitespace, c) >= 0 && (i == 0 || i == len(text)-1)) {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}
