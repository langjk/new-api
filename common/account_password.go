package common

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	MinAccountPasswordLength        = 15
	PassphraseAccountPasswordLength = 20
	MaxAccountPasswordLength        = 128
	accountPasswordMemory           = 19 * 1024
	accountPasswordTime             = 2
	accountPasswordSaltBytes        = 16
	accountPasswordKeyBytes         = 32
)

var (
	ErrAccountPasswordLength = errors.New("Password must contain between 15 and 128 characters.")
	ErrAccountPasswordWeak   = errors.New("Password must be rated Strong: use at least 15 characters with 2 character types, or 20+ characters, and avoid easy-to-guess patterns.")
	ErrAccountPasswordSame   = errors.New("New password must be different from current password")
	ErrPasswordLegacyLimit   = errors.New("Long passwords are unavailable until the password storage upgrade is complete.")
)

var commonAccountPasswords = []string{
	"password",
	"passw0rd",
	"qwerty",
	"letmein",
	"welcome",
	"admin",
	"iloveyou",
	"monkey",
	"dragon",
	"abc123",
	"111111",
	"123123",
	"123456",
}

var straightAccountPasswordRuns = []string{
	"0123456789",
	"abcdefghijklmnopqrstuvwxyz",
	"qwertyuiop",
	"asdfghjkl",
	"zxcvbnm",
}

func isCommonPasswordSuffixRune(r rune) bool {
	return unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r)
}

func isGuessableAccountPassword(password string) bool {
	lowercase := strings.ToLower(password)
	for _, commonWord := range commonAccountPasswords {
		suffix, ok := strings.CutPrefix(lowercase, commonWord)
		if !ok {
			continue
		}
		allSuffix := true
		for _, r := range suffix {
			if !isCommonPasswordSuffixRune(r) {
				allSuffix = false
				break
			}
		}
		if allSuffix {
			return true
		}
	}
	runes := []rune(lowercase)
	if len(runes) < 4 {
		return false
	}
	allSame := true
	for i := 1; i < len(runes); i++ {
		if runes[i] != runes[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return true
	}
	for _, run := range straightAccountPasswordRuns {
		positions := make([]int, len(runes))
		inRun := true
		for i, r := range runes {
			pos := strings.IndexRune(run, r)
			if pos == -1 {
				inRun = false
				break
			}
			positions[i] = pos
		}
		if !inRun {
			continue
		}
		runLen := len(run)
		for _, step := range [2]int{1, runLen - 1} {
			straight := true
			for i := 1; i < len(positions); i++ {
				if positions[i] != (positions[i-1]+step)%runLen {
					straight = false
					break
				}
			}
			if straight {
				return true
			}
		}
	}
	return false
}

// ValidateNewAccountPassword applies only when a user chooses a new password.
// Authentication must continue to accept historical passwords without applying
// the new policy. Do not normalize passwords, including surrounding whitespace.
func ValidateNewAccountPassword(password string) error {
	if !utf8.ValidString(password) {
		return ErrAccountPasswordLength
	}
	runeCount := utf8.RuneCountInString(password)
	if runeCount < MinAccountPasswordLength || runeCount > MaxAccountPasswordLength {
		return ErrAccountPasswordLength
	}
	if isGuessableAccountPassword(password) {
		return ErrAccountPasswordWeak
	}
	var hasLower, hasUpper, hasDigit, hasSymbol bool
	for _, r := range password {
		if unicode.Is(unicode.Ll, r) {
			hasLower = true
		}
		if unicode.Is(unicode.Lu, r) {
			hasUpper = true
		}
		if unicode.IsNumber(r) {
			hasDigit = true
		}
		if unicode.IsPunct(r) || unicode.IsSymbol(r) {
			hasSymbol = true
		}
	}
	variety := 0
	if hasLower {
		variety++
	}
	if hasUpper {
		variety++
	}
	if hasDigit {
		variety++
	}
	if hasSymbol {
		variety++
	}
	if runeCount < PassphraseAccountPasswordLength && variety < 2 {
		return ErrAccountPasswordWeak
	}
	return nil
}

// GenerateStrongAccountPassword creates a cryptographically random password
// that satisfies ValidateNewAccountPassword (Strong tier).
func GenerateStrongAccountPassword() (string, error) {
	const (
		lowerChars = "abcdefghijkmnopqrstuvwxyz"
		upperChars = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		digitChars = "23456789"
		allChars   = lowerChars + upperChars + digitChars
		length     = 20
	)
	pickChar := func(alphabet string) (byte, error) {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return 0, err
		}
		return alphabet[n.Int64()], nil
	}
	for range 8 {
		buf := make([]byte, length)
		var err error
		if buf[0], err = pickChar(lowerChars); err != nil {
			return "", err
		}
		if buf[1], err = pickChar(upperChars); err != nil {
			return "", err
		}
		if buf[2], err = pickChar(digitChars); err != nil {
			return "", err
		}
		for i := 3; i < length; i++ {
			if buf[i], err = pickChar(allChars); err != nil {
				return "", err
			}
		}
		for i := length - 1; i > 0; i-- {
			jBig, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
			if err != nil {
				return "", err
			}
			j := int(jBig.Int64())
			buf[i], buf[j] = buf[j], buf[i]
		}
		candidate := string(buf)
		if ValidateNewAccountPassword(candidate) == nil {
			return candidate, nil
		}
	}
	return "", errors.New("failed to generate strong account password")
}

// HashAccountPassword is for account passwords, not MFA backup codes. The
// temporary bcrypt mode permits rolling out dual-format readers to all nodes
// before enabling Argon2id writes. Existing hashes are never rewritten in bulk.
func HashAccountPassword(password string) (string, error) {
	if err := ValidateNewAccountPassword(password); err != nil {
		return "", err
	}
	switch os.Getenv("ACCOUNT_PASSWORD_HASH_ALGORITHM") {
	case "bcrypt":
		if len(password) > 72 {
			return "", ErrPasswordLegacyLimit
		}
		return Password2Hash(password)
	case "", "argon2id":
	default:
		return "", errors.New("Unsupported account password hashing configuration.")
	}
	salt := make([]byte, accountPasswordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate account password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, accountPasswordTime, accountPasswordMemory, 1, accountPasswordKeyBytes)
	return fmt.Sprintf("$argon2id$v=19$m=19456,t=2,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func validateArgon2AccountPassword(password, encoded string) bool {
	// Bound both plaintext and parameters before invoking a memory-hard KDF.
	// Only the version/parameters emitted by this application are accepted.
	if len(password) > MaxAccountPasswordLength*utf8.UTFMax || len(encoded) > 256 {
		return false
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=19456,t=2,p=1" {
		return false
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) != accountPasswordSaltBytes {
		return false
	}
	expected, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(expected) != accountPasswordKeyBytes {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, accountPasswordTime, accountPasswordMemory, 1, accountPasswordKeyBytes)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}
