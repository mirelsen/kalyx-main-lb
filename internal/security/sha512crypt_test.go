package security

import "testing"

func TestSHA512CryptVerify(t *testing.T) {
	encoded := "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	if !VerifySHA512Crypt("Hello world!", encoded) {
		t.Fatal("expected glibc/php sha512-crypt vector to verify")
	}
	if VerifySHA512Crypt("wrong", encoded) {
		t.Fatal("wrong password should fail")
	}
	if VerifySHA512Crypt("x", "$2a$10$notcrypt") {
		t.Fatal("non sha512 hash should fail")
	}
}
