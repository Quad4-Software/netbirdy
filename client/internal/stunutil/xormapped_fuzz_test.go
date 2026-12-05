package stunutil

import (
	"testing"

	"github.com/pion/stun/v3"
)

// FuzzParseXORMappedAddress feeds hostile STUN messages to the decoder. It
// must never panic and never read past a truncated attribute.
func FuzzParseXORMappedAddress(f *testing.F) {
	valid := stun.New()
	valid.Type = stun.NewType(stun.MethodBinding, stun.ClassSuccessResponse)
	valid.TransactionID = stun.NewTransactionID()
	addr := &stun.XORMappedAddress{IP: []byte{10, 0, 0, 1}, Port: 3478}
	if err := addr.AddTo(valid); err == nil {
		f.Add(valid.Raw)
	}
	f.Add([]byte{})
	f.Add([]byte{0x01, 0x01, 0x00, 0x04})
	f.Fuzz(func(t *testing.T, raw []byte) {
		msg := &stun.Message{Raw: append([]byte(nil), raw...)}
		if err := msg.Decode(); err != nil {
			return
		}
		_, _ = ParseXORMappedAddress(msg)
	})
}
