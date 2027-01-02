package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// The Standard security handler of PDF 32000-1, section 7.6, written from the
// specification so the reader is checked against something other than itself.

var pad = []byte("\x28\xBF\x4E\x5E\x4E\x75\x8A\x41\x64\x00\x4E\x56\xFF\xFA\x01\x08\x2E\x2E\x00\xB6\xD0\x68\x3E\x80\x2F\x0C\xA9\xFE\x64\x53\x69\x7A")

var fileID = []byte("0123456789abcdef")

func xorRC4(key, b []byte) []byte {
	c, _ := rc4.NewCipher(key)
	out := make([]byte, len(b))
	c.XORKeyStream(out, b)
	return out
}

func security(password string, r, bits int) (key, o, u []byte) {
	o = bytes.Repeat([]byte{'O'}, 32)
	padded := append([]byte(password), pad...)[:32]
	h := md5.New()
	h.Write(padded)
	h.Write(o)
	h.Write([]byte{0xfc, 0xff, 0xff, 0xff}) // P = -4
	h.Write(fileID)
	key = h.Sum(nil)[:bits/8]
	if r >= 3 {
		for range 50 {
			s := md5.Sum(key)
			key = s[:bits/8]
		}
	}
	if r == 2 {
		return key, o, xorRC4(key, pad)
	}
	s := md5.Sum(append(append([]byte{}, pad...), fileID...))
	u = s[:]
	for i := range 20 {
		k := bytes.Clone(key)
		for j := range k {
			k[j] ^= byte(i)
		}
		u = xorRC4(k, u)
	}
	return key, o, append(u, make([]byte, 16)...)
}

func seal(key []byte, useAES bool, id int, plain []byte) []byte {
	in := append(bytes.Clone(key), byte(id), byte(id>>8), byte(id>>16), 0, 0)
	if useAES {
		in = append(in, "sAlT"...)
	}
	s := md5.Sum(in)
	k := s[:min(len(key)+5, 16)]
	if !useAES {
		return xorRC4(k, plain)
	}
	n := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(n)}, n)...)
	iv := bytes.Repeat([]byte{7}, 16)
	block, _ := aes.NewCipher(k)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(padded, padded)
	return append(iv, padded...)
}

func encrypted(password string, v, r, bits int) []byte {
	key, o, u := security(password, r, bits)
	useAES := v == 4
	cf := ""
	if useAES {
		cf = "/CF << /StdCF << /CFM /AESV2 /AuthEvent /DocOpen /Length 16 >> >> /StmF /StdCF /StrF /StdCF"
	}
	enc := fmt.Sprintf("<< /Filter /Standard /V %d /R %d /Length %d /P -4 /O <%x> /U <%x> %s >>", v, r, bits, o, u, cf)
	return buildPDF(fmt.Sprintf("/Encrypt 2 0 R /ID [<%x> <%x>]", fileID, fileID),
		fmt.Sprintf("<< /Type /Catalog /S <%x> /T 3 0 R >>", seal(key, useAES, 1, []byte("secret string"))),
		enc,
		stm("", seal(key, useAES, 3, []byte("secret stream body, longer than one block"))))
}

func TestEncryptedFiles(t *testing.T) {
	for _, c := range []struct {
		name       string
		v, r, bits int
	}{{"rc4 128", 2, 3, 128}, {"aes 128", 4, 4, 128}} {
		for _, password := range []string{"", "hunter2"} {
			file := encrypted(password, c.v, c.r, c.bits)
			tries := []string{"wrong", password}
			pw := func() string {
				next := tries[0]
				tries = tries[1:]
				return next
			}
			rd, err := NewReaderEncrypted(bytes.NewReader(file), int64(len(file)), pw)
			if err != nil {
				t.Errorf("%s %q: %v", c.name, password, err)
				continue
			}
			root := rd.Trailer().Key("Root")
			// AES keeps its block padding on strings.
			if got := root.Key("S").RawString(); !strings.HasPrefix(got, "secret string") {
				t.Errorf("%s: string = %q", c.name, got)
			}
			got, err := io.ReadAll(root.Key("T").Reader())
			if (err != nil && !errors.Is(err, io.ErrUnexpectedEOF)) || !strings.HasPrefix(string(got), "secret stream body, longer than one block") {
				t.Errorf("%s: stream = %q, %v", c.name, got, err)
			}
		}
		locked := encrypted("hunter2", c.v, c.r, c.bits)
		if _, err := NewReader(bytes.NewReader(locked), int64(len(locked))); !errors.Is(err, ErrInvalidPassword) {
			t.Errorf("%s without a password: %v", c.name, err)
		}
		if _, err := NewReaderEncrypted(bytes.NewReader(locked), int64(len(locked)), func() string { return "" }); !errors.Is(err, ErrInvalidPassword) {
			t.Errorf("%s giving up: %v", c.name, err)
		}
	}
}

func TestUnsupportedEncryption(t *testing.T) {
	o := strings.Repeat("4f", 32)
	good := "/Filter /Standard /V 2 /R 3 /Length 128 /P -4 /O <" + o + "> /U <" + o + ">"
	id := "/ID [<00> <00>]"
	aesCF := func(cf, stmf, strf string) string {
		return "/Filter /Standard /V 4 /R 4 /Length 128 /O <" + o + "> /U <" + o + "> " + cf + " " + stmf + " " + strf
	}
	ok := "/CF << /S << /CFM /AESV2 >> >>"
	for name, c := range map[string][2]string{
		"filter":      {"/Filter /Other", id},
		"key length":  {"/Filter /Standard /Length 12", id},
		"version":     {"/Filter /Standard /V 3", id},
		"no id":       {good, ""},
		"id type":     {good, "/ID [1]"},
		"revision 1":  {strings.Replace(good, "/R 3", "/R 1", 1), id},
		"revision 6":  {strings.Replace(good, "/R 3", "/R 6", 1), id},
		"short O":     {"/Filter /Standard /V 2 /R 3 /O <00> /U <00>", id},
		"v4 no CF":    {aesCF("", "/StmF /S", "/StrF /S"), id},
		"v4 no StmF":  {aesCF(ok, "", "/StrF /S"), id},
		"v4 no StrF":  {aesCF(ok, "/StmF /S", ""), id},
		"v4 mixed":    {aesCF(ok, "/StmF /S", "/StrF /T"), id},
		"v4 auth":     {aesCF("/CF << /S << /CFM /AESV2 /AuthEvent /EFOpen >> >>", "/StmF /S", "/StrF /S"), id},
		"v4 length":   {aesCF("/CF << /S << /CFM /AESV2 /Length 32 >> >>", "/StmF /S", "/StrF /S"), id},
		"v4 method":   {aesCF("/CF << /S << /CFM /V2 >> >>", "/StmF /S", "/StrF /S"), id},
		"wrong check": {good, id},
	} {
		file := buildPDF("/Encrypt 2 0 R "+c[1], "<< /Type /Catalog >>", "<< "+c[0]+" >>")
		if _, err := NewReaderEncrypted(bytes.NewReader(file), int64(len(file)), nil); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
}

func Test40BitEncryption(t *testing.T) {
	file := encrypted("", 1, 2, 40)
	rd := read(t, file)
	if got := rd.Trailer().Key("Root").Key("S").RawString(); got != "secret string" {
		t.Fatalf("regression: read.go cryptKey keeps all 16 digest bytes; the object key is min(key length+5, 16), so 40-bit files decrypt to noise (got %q)", got)
	}
}
