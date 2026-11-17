package security

import (
	"strings"

	"github.com/GehirnInc/crypt/sha512_crypt"
)

func VerifySHA512Crypt(password, encoded string) bool {
	encoded = strings.TrimSpace(encoded)
	if !strings.HasPrefix(encoded, "$6$") {
		return false
	}
	return sha512_crypt.New().Verify(encoded, []byte(password)) == nil
}
