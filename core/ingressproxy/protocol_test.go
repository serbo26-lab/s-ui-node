package ingressproxy

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/netip"
	"testing"
)

func testEndpoints(ipv6 bool) Endpoints {
	if ipv6 {
		return Endpoints{netip.MustParseAddrPort("[2001:db8::77]:12345"), netip.MustParseAddrPort("[2001:db8::1]:443")}
	}
	return Endpoints{netip.MustParseAddrPort("192.0.2.77:12345"), netip.MustParseAddrPort("192.0.2.1:443")}
}

func TestHeaderRoundTripLeavesApplicationBytesUntouched(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		var data bytes.Buffer
		expected := testEndpoints(ipv6)
		if err := Write(&data, expected); err != nil {
			t.Fatal(err)
		}
		data.WriteString("TLS application bytes")
		actual, err := Read(&data)
		if err != nil || actual != expected || data.String() != "TLS application bytes" {
			t.Fatal("header changed endpoints or consumed the TLS payload", actual, err)
		}
	}
}

func TestInvalidFramesAreRejectedBeforePayloadAllocation(t *testing.T) {
	var data bytes.Buffer
	if err := Write(&data, testEndpoints(false)); err != nil {
		t.Fatal(err)
	}
	for _, field := range []int{0, 12, 13, 14, 15, 24, 25} {
		value := append([]byte(nil), data.Bytes()...)
		if field == 24 || field == 25 {
			value[24], value[25] = 0, 0
		} else {
			value[field] = 0xff
		}
		if _, err := Read(bytes.NewReader(value)); err == nil {
			t.Fatal("invalid header accepted", field)
		}
	}
	for size := 0; size < data.Len(); size++ {
		if _, err := Read(bytes.NewReader(data.Bytes()[:size])); err == nil {
			t.Fatal("truncated header accepted", size)
		}
	}
	value := append([]byte(nil), data.Bytes()...)
	binary.BigEndian.PutUint16(value[14:16], 65535)
	if _, err := Read(bytes.NewReader(value)); err == nil {
		t.Fatal("unbounded header accepted")
	}
}

type shortWriter struct{ bytes.Buffer }

func (w *shortWriter) Write(data []byte) (int, error) {
	if len(data) > 2 {
		data = data[:2]
	}
	return w.Buffer.Write(data)
}

type stoppedWriter struct{}

func (stoppedWriter) Write([]byte) (int, error) { return 0, nil }

func TestHeaderHandlesShortWritesAndInvalidAddresses(t *testing.T) {
	var writer shortWriter
	if err := Write(&writer, testEndpoints(true)); err != nil {
		t.Fatal(err)
	}
	if actual, err := Read(&writer); err != nil || actual != testEndpoints(true) {
		t.Fatal(actual, err)
	}
	if err := Write(stoppedWriter{}, testEndpoints(false)); err != io.ErrShortWrite {
		t.Fatal("a stalled writer was accepted", err)
	}
	invalid := testEndpoints(false)
	invalid.Source = netip.MustParseAddrPort("0.0.0.0:123")
	if Write(io.Discard, invalid) == nil {
		t.Fatal("unspecified source accepted")
	}
}
