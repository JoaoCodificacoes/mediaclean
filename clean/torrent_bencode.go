package clean

import (
	"bytes"
	"fmt"
)

// bkind is the type of a bencoded value.
type bkind uint8

// The four bencode types.
const (
	bInt bkind = iota + 1
	bStr
	bList
	bDict
)

// bval is one bencoded value. raw is its exact bytes in the input, so a value
// that is kept is copied, never re-encoded: the info dictionary's bytes must
// stay identical for the info-hash to stay the same.
type bval struct {
	kind bkind
	raw  []byte
	str  []byte   // bStr: the string bytes
	list []bval   // bList: items in input order
	dict []bentry // bDict: entries in input order, keys strictly increasing
}

// bentry is one key and value of a bencoded dictionary.
type bentry struct {
	key []byte
	val bval
}

// bparser reads bencode strictly. Integers have no leading zeros and no "-0";
// string lengths have no leading zeros; dictionary keys are strings that
// appear once each in strictly increasing byte order. Anything else is refused.
type bparser struct {
	data []byte
	pos  int
	j    *job
}

// value reads the value at the current position. depth is the nesting level of
// the value: the top-level dictionary is at depth 0.
func (p *bparser) value(depth int) (bval, error) {
	if depth > p.j.opts.MaxDepth {
		return bval{}, fmt.Errorf("%w: torrent nesting deeper than %d", ErrLimit, p.j.opts.MaxDepth)
	}
	if err := p.j.tick(); err != nil {
		return bval{}, err
	}
	if p.pos >= len(p.data) {
		return bval{}, fmt.Errorf("%w: torrent ends inside a value", ErrMalformed)
	}
	start := p.pos
	c := p.data[p.pos]
	switch {
	case c == 'i':
		return p.integer(start)
	case isDigit(c):
		s, err := p.str()
		if err != nil {
			return bval{}, err
		}
		return bval{kind: bStr, raw: p.data[start:p.pos], str: s}, nil
	case c == 'l':
		return p.list(start, depth)
	case c == 'd':
		return p.dict(start, depth)
	}
	return bval{}, fmt.Errorf("%w: bad bencode token in torrent", ErrMalformed)
}

// integer reads i<digits>e. start is the offset of the 'i'.
func (p *bparser) integer(start int) (bval, error) {
	p.pos++
	neg := false
	if p.pos < len(p.data) && p.data[p.pos] == '-' {
		neg = true
		p.pos++
	}
	first := p.pos
	for p.pos < len(p.data) && isDigit(p.data[p.pos]) {
		p.pos++
	}
	digits := p.data[first:p.pos]
	if len(digits) == 0 || p.pos >= len(p.data) || p.data[p.pos] != 'e' {
		return bval{}, fmt.Errorf("%w: bad integer in torrent", ErrMalformed)
	}
	if len(digits) > 1 && digits[0] == '0' {
		return bval{}, fmt.Errorf("%w: integer with a leading zero in torrent", ErrMalformed)
	}
	if neg && len(digits) == 1 && digits[0] == '0' {
		return bval{}, fmt.Errorf("%w: negative zero in torrent", ErrMalformed)
	}
	p.pos++
	return bval{kind: bInt, raw: p.data[start:p.pos]}, nil
}

// str reads <length>:<bytes>. The length must fit in the rest of the input.
func (p *bparser) str() ([]byte, error) {
	start := p.pos
	n := 0
	for p.pos < len(p.data) && isDigit(p.data[p.pos]) {
		if p.pos-start > 0 && p.data[start] == '0' {
			return nil, fmt.Errorf("%w: string length with a leading zero in torrent", ErrMalformed)
		}
		n = n*10 + int(p.data[p.pos]-'0')
		if n > len(p.data) {
			return nil, fmt.Errorf("%w: string runs past the end of the torrent", ErrMalformed)
		}
		p.pos++
	}
	if p.pos == start || p.pos >= len(p.data) || p.data[p.pos] != ':' {
		return nil, fmt.Errorf("%w: bad string in torrent", ErrMalformed)
	}
	p.pos++
	if n > len(p.data)-p.pos {
		return nil, fmt.Errorf("%w: string runs past the end of the torrent", ErrMalformed)
	}
	s := p.data[p.pos : p.pos+n]
	p.pos += n
	return s, nil
}

// list reads l<items>e.
func (p *bparser) list(start, depth int) (bval, error) {
	p.pos++
	v := bval{kind: bList}
	for {
		if p.pos >= len(p.data) {
			return bval{}, fmt.Errorf("%w: torrent list is not terminated", ErrMalformed)
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			break
		}
		item, err := p.value(depth + 1)
		if err != nil {
			return bval{}, err
		}
		v.list = append(v.list, item)
	}
	v.raw = p.data[start:p.pos]
	return v, nil
}

// dict reads d<key value pairs>e. Keys must be strings in strictly increasing
// order, so no key is repeated and the encoding is the canonical one.
func (p *bparser) dict(start, depth int) (bval, error) {
	p.pos++
	v := bval{kind: bDict}
	var prev []byte
	for {
		if p.pos >= len(p.data) {
			return bval{}, fmt.Errorf("%w: torrent dictionary is not terminated", ErrMalformed)
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			break
		}
		if !isDigit(p.data[p.pos]) {
			return bval{}, fmt.Errorf("%w: torrent dictionary key is not a string", ErrMalformed)
		}
		key, err := p.str()
		if err != nil {
			return bval{}, err
		}
		if prev != nil && bytes.Compare(key, prev) <= 0 {
			return bval{}, fmt.Errorf("%w: torrent dictionary keys are repeated or not sorted", ErrMalformed)
		}
		prev = key
		if p.pos >= len(p.data) {
			return bval{}, fmt.Errorf("%w: torrent dictionary ends after a key", ErrMalformed)
		}
		val, err := p.value(depth + 1)
		if err != nil {
			return bval{}, err
		}
		v.dict = append(v.dict, bentry{key: key, val: val})
	}
	v.raw = p.data[start:p.pos]
	return v, nil
}

// lookup returns the value of key in a dictionary, or nil when it is absent.
func (v bval) lookup(key string) *bval {
	for i := range v.dict {
		if string(v.dict[i].key) == key {
			return &v.dict[i].val
		}
	}
	return nil
}

// isDigit reports whether c is an ASCII decimal digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// bencodeString writes a bencoded string.
func bencodeString(s []byte) []byte {
	out := []byte(fmt.Sprintf("%d:", len(s)))
	return append(out, s...)
}
