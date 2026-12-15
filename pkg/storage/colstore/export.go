package colstore

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

// ExportCSV writes a ColumnStore as an RFC 4180 CSV with "name [unit]" headers.
func ExportCSV(w io.Writer, cs *ColumnStore) error {
	if w == nil {
		return errors.New("colstore: nil writer")
	}
	if cs == nil || len(cs.Columns) == 0 {
		return errors.New("colstore: empty ColumnStore")
	}
	rows := len(cs.Columns[0].Values)
	for _, c := range cs.Columns[1:] {
		if len(c.Values) != rows {
			return fmt.Errorf("colstore: column %q has %d rows, want %d", c.Name, len(c.Values), rows)
		}
	}
	cw := csv.NewWriter(w)
	hdr := make([]string, len(cs.Columns))
	for i, c := range cs.Columns {
		if c.Unit != "" {
			hdr[i] = fmt.Sprintf("%s [%s]", c.Name, c.Unit)
		} else {
			hdr[i] = c.Name
		}
	}
	if err := cw.Write(hdr); err != nil {
		return err
	}
	rec := make([]string, len(cs.Columns))
	for r := 0; r < rows; r++ {
		for i, c := range cs.Columns {
			rec[i] = strconv.FormatFloat(c.Values[r], 'g', 15, 64)
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ExportJSON writes a ColumnStore as a structured JSON object with provenance and columns.
func ExportJSON(w io.Writer, cs *ColumnStore) error {
	if w == nil {
		return errors.New("colstore: nil writer")
	}
	if cs == nil {
		return errors.New("colstore: nil ColumnStore")
	}
	type jsonCol struct {
		Name   string    `json:"name"`
		Unit   string    `json:"unit,omitempty"`
		Values []float64 `json:"values"`
	}
	payload := struct {
		Schema     string    `json:"schema"`
		Provenance string    `json:"provenance"`
		Columns    []jsonCol `json:"columns"`
	}{
		Schema:     cs.Schema,
		Provenance: cs.Provenance,
		Columns:    make([]jsonCol, len(cs.Columns)),
	}
	for i, c := range cs.Columns {
		payload.Columns[i] = jsonCol{Name: c.Name, Unit: c.Unit, Values: c.Values}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

// ExportMATLABv5 writes a valid MATLAB Level-5 (.mat) binary file containing
// each column as a double-precision 1xN column vector (miMATRIX / mxDOUBLE_CLASS).
// Pure Go, zero external dependencies.
func ExportMATLABv5(w io.Writer, cs *ColumnStore) error {
	if w == nil {
		return errors.New("colstore: nil writer")
	}
	if cs == nil {
		return errors.New("colstore: nil ColumnStore")
	}
	var hdr [128]byte
	desc := "MATLAB 5.0 MAT-file, Platform: Gongjang-core, Created by github.com/NullPunktsystems/Gongjang-core"
	copy(hdr[:116], desc)
	for i := len(desc); i < 116; i++ {
		hdr[i] = ' '
	}
	binary.LittleEndian.PutUint16(hdr[124:126], 0x0100)
	hdr[126] = 'I'
	hdr[127] = 'M'
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}

	const (
		miINT8   uint32 = 1
		miINT32  uint32 = 5
		miUINT32 uint32 = 6
		miDOUBLE uint32 = 9
		miMATRIX uint32 = 14
		mxDOUBLE uint32 = 6
	)

	writePadded := func(buf *bytes.Buffer, dataType uint32, payload []byte) {
		var tag [8]byte
		binary.LittleEndian.PutUint32(tag[0:4], dataType)
		binary.LittleEndian.PutUint32(tag[4:8], uint32(len(payload)))
		buf.Write(tag[:])
		buf.Write(payload)
		if pad := (8 - (len(payload) % 8)) % 8; pad > 0 {
			var zeros [8]byte
			buf.Write(zeros[:pad])
		}
	}

	for _, col := range cs.Columns {
		var elem bytes.Buffer

		var flags [8]byte
		binary.LittleEndian.PutUint32(flags[0:4], mxDOUBLE)
		writePadded(&elem, miUINT32, flags[:])

		var dims [8]byte
		binary.LittleEndian.PutUint32(dims[0:4], uint32(len(col.Values)))
		binary.LittleEndian.PutUint32(dims[4:8], 1)
		writePadded(&elem, miINT32, dims[:])

		writePadded(&elem, miINT8, []byte(col.Name))

		rawVals := make([]byte, len(col.Values)*8)
		for i, v := range col.Values {
			binary.LittleEndian.PutUint64(rawVals[i*8:i*8+8], math.Float64bits(v))
		}
		writePadded(&elem, miDOUBLE, rawVals)

		var outerTag [8]byte
		binary.LittleEndian.PutUint32(outerTag[0:4], miMATRIX)
		binary.LittleEndian.PutUint32(outerTag[4:8], uint32(elem.Len()))
		if _, err := w.Write(outerTag[:]); err != nil {
			return err
		}
		if _, err := w.Write(elem.Bytes()); err != nil {
			return err
		}
	}
	return nil
}
