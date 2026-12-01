package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

// Canonical RFC 7049 CBOR encoder/decoder for CTAP2 messages.
// Supports int64/uint64, []byte, string, bool, nil, []any, and map[any]any.

func cborEncode(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := encodeVal(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeHead(buf *bytes.Buffer, major byte, val uint64) {
	mt := major << 5
	switch {
	case val <= 23:
		buf.WriteByte(mt | byte(val))
	case val <= 0xff:
		buf.WriteByte(mt | 24)
		buf.WriteByte(byte(val))
	case val <= 0xffff:
		buf.WriteByte(mt | 25)
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(val))
		buf.Write(b[:])
	case val <= 0xffffffff:
		buf.WriteByte(mt | 26)
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(val))
		buf.Write(b[:])
	default:
		buf.WriteByte(mt | 27)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], val)
		buf.Write(b[:])
	}
}

func encodeVal(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteByte(0xf6)
	case bool:
		if x {
			buf.WriteByte(0xf5)
		} else {
			buf.WriteByte(0xf4)
		}
	case int:
		return encodeInt64(buf, int64(x))
	case int64:
		return encodeInt64(buf, x)
	case uint64:
		encodeHead(buf, 0, x)
	case []byte:
		encodeHead(buf, 2, uint64(len(x)))
		buf.Write(x)
	case string:
		encodeHead(buf, 3, uint64(len(x)))
		buf.WriteString(x)
	case []any:
		encodeHead(buf, 4, uint64(len(x)))
		for _, elem := range x {
			if err := encodeVal(buf, elem); err != nil {
				return err
			}
		}
	case []string:
		encodeHead(buf, 4, uint64(len(x)))
		for _, elem := range x {
			if err := encodeVal(buf, elem); err != nil {
				return err
			}
		}
	case []int:
		encodeHead(buf, 4, uint64(len(x)))
		for _, elem := range x {
			if err := encodeVal(buf, elem); err != nil {
				return err
			}
		}
	case map[any]any:
		return encodeMapAny(buf, x)
	case map[int]any:
		m := make(map[any]any, len(x))
		for k, val := range x {
			m[k] = val
		}
		return encodeMapAny(buf, m)
	case map[string]any:
		m := make(map[any]any, len(x))
		for k, val := range x {
			m[k] = val
		}
		return encodeMapAny(buf, m)
	case map[string]bool:
		m := make(map[any]any, len(x))
		for k, val := range x {
			m[k] = val
		}
		return encodeMapAny(buf, m)
	default:
		return fmt.Errorf("unsupported CBOR type %T", v)
	}
	return nil
}

func encodeInt64(buf *bytes.Buffer, n int64) error {
	if n >= 0 {
		encodeHead(buf, 0, uint64(n))
	} else {
		encodeHead(buf, 1, uint64(-1-n))
	}
	return nil
}

type kvEncoded struct {
	keyBytes []byte
	valBytes []byte
}

func encodeMapAny(buf *bytes.Buffer, m map[any]any) error {
	items := make([]kvEncoded, 0, len(m))
	for k, v := range m {
		kb, err := cborEncode(k)
		if err != nil {
			return err
		}
		vb, err := cborEncode(v)
		if err != nil {
			return err
		}
		items = append(items, kvEncoded{keyBytes: kb, valBytes: vb})
	}
	// RFC 7049 canonical map key ordering: shorter length first, then lexicographical.
	sort.Slice(items, func(i, j int) bool {
		if len(items[i].keyBytes) != len(items[j].keyBytes) {
			return len(items[i].keyBytes) < len(items[j].keyBytes)
		}
		return bytes.Compare(items[i].keyBytes, items[j].keyBytes) < 0
	})
	encodeHead(buf, 5, uint64(len(items)))
	for _, it := range items {
		buf.Write(it.keyBytes)
		buf.Write(it.valBytes)
	}
	return nil
}

// Decoder

type cborDec struct {
	data []byte
	pos  int
}

func cborDecode(data []byte) (any, error) {
	if len(data) == 0 {
		return map[any]any{}, nil
	}
	d := &cborDec{data: data}
	v, err := d.readVal()
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (d *cborDec) readByte() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, errors.New("unexpected EOF")
	}
	b := d.data[d.pos]
	d.pos++
	return b, nil
}

func (d *cborDec) readN(n int) ([]byte, error) {
	if n < 0 || d.pos+n > len(d.data) {
		return nil, errors.New("unexpected EOF")
	}
	b := d.data[d.pos : d.pos+n]
	d.pos += n
	return b, nil
}

func (d *cborDec) readUint(ai byte) (uint64, error) {
	switch {
	case ai <= 23:
		return uint64(ai), nil
	case ai == 24:
		b, err := d.readByte()
		return uint64(b), err
	case ai == 25:
		b, err := d.readN(2)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint16(b)), nil
	case ai == 26:
		b, err := d.readN(4)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint32(b)), nil
	case ai == 27:
		b, err := d.readN(8)
		if err != nil {
			return 0, err
		}
		return binary.BigEndian.Uint64(b), nil
	default:
		return 0, fmt.Errorf("unsupported CBOR additional info %d", ai)
	}
}

func (d *cborDec) readVal() (any, error) {
	hdr, err := d.readByte()
	if err != nil {
		return nil, err
	}
	major := hdr >> 5
	ai := hdr & 0x1f

	switch major {
	case 0: // unsigned int
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		return int64(u), nil
	case 1: // negative int
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		return -1 - int64(u), nil
	case 2: // byte string
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		b, err := d.readN(int(n))
		if err != nil {
			return nil, err
		}
		cp := make([]byte, len(b))
		copy(cp, b)
		return cp, nil
	case 3: // text string
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		b, err := d.readN(int(n))
		if err != nil {
			return nil, err
		}
		return string(b), nil
	case 4: // array
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		arr := make([]any, int(n))
		for i := range arr {
			v, err := d.readVal()
			if err != nil {
				return nil, err
			}
			arr[i] = v
		}
		return arr, nil
	case 5: // map
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		m := make(map[any]any, int(n))
		for i := 0; i < int(n); i++ {
			k, err := d.readVal()
			if err != nil {
				return nil, err
			}
			v, err := d.readVal()
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		return m, nil
	case 7: // simple / float
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		default:
			return nil, fmt.Errorf("unsupported CBOR simple value %d", ai)
		}
	default:
		return nil, fmt.Errorf("unsupported CBOR major type %d", major)
	}
}
