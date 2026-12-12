package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const encryptedSecretPrefix = "enc:v1:"

func deriveAES256Key(secret string) []byte {
	sum := sha256.Sum256([]byte("ai_router:api_key:v1:" + secret))
	key := make([]byte, len(sum))
	copy(key, sum[:])
	return key
}

func isInMemoryPath(dbPath string) bool {
	return dbPath == ":memory:" ||
		strings.HasPrefix(dbPath, "file::memory:") ||
		strings.Contains(dbPath, "mode=memory")
}

// resolveEncryptionKey returns a 32-byte AES-256 key and, if an on-disk key file
// was used/created, the path to that key file.
func resolveEncryptionKey(dbPath, explicitSecret string) ([]byte, string, error) {
	secret := strings.TrimSpace(explicitSecret)
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("API_KEY_ENCRYPTION_KEY"))
	}
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("ENCRYPTION_KEY"))
	}
	if secret != "" {
		return deriveAES256Key(secret), "", nil
	}

	if isInMemoryPath(dbPath) {
		key := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, "", fmt.Errorf("generate ephemeral encryption key: %w", err)
		}
		return key, "", nil
	}

	keyPath := dbPath + ".key"
	key, err := loadOrCreateKeyFile(keyPath)
	if err != nil {
		return nil, "", err
	}
	return key, keyPath, nil
}

func loadOrCreateKeyFile(keyPath string) ([]byte, error) {
	if existing, err := os.ReadFile(keyPath); err == nil {
		return parseHexKey(keyPath, existing)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read encryption key file %s: %w", keyPath, err)
	}

	if dir := filepath.Dir(keyPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create key directory: %w", err)
		}
	}

	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}

	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			existing, readErr := os.ReadFile(keyPath)
			if readErr != nil {
				return nil, fmt.Errorf("read encryption key file %s: %w", keyPath, readErr)
			}
			return parseHexKey(keyPath, existing)
		}
		return nil, fmt.Errorf("create encryption key file %s: %w", keyPath, err)
	}

	encoded := hex.EncodeToString(key) + "\n"
	_, writeErr := f.WriteString(encoded)
	closeErr := f.Close()
	if writeErr != nil {
		return nil, fmt.Errorf("write encryption key file %s: %w", keyPath, writeErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close encryption key file %s: %w", keyPath, closeErr)
	}
	return key, nil
}

func parseHexKey(keyPath string, raw []byte) ([]byte, error) {
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != 32 {
		return nil, fmt.Errorf("invalid encryption key file %s: expected 64 hex characters", keyPath)
	}
	return decoded, nil
}

func newAEAD(key32 []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key32)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm cipher: %w", err)
	}
	return aead, nil
}

func (d *DB) encryptSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if d.aead == nil {
		return "", errors.New("database encryption cipher is not initialized")
	}
	nonce := make([]byte, d.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := d.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return encryptedSecretPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (d *DB) decryptSecret(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, encryptedSecretPrefix) {
		// Legacy plaintext value stored prior to encryption support.
		return stored, nil
	}
	if d.aead == nil {
		return "", errors.New("database encryption cipher is not initialized")
	}
	payload := strings.TrimPrefix(stored, encryptedSecretPrefix)
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("decode encrypted api key: %w", err)
	}
	nonceSize := d.aead.NonceSize()
	if len(data) < nonceSize {
		return "", errors.New("encrypted api key payload is truncated")
	}
	nonce, ciphertext := data[:nonceSize], data[nonceSize:]
	plaintext, err := d.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt provider api key (verify API_KEY_ENCRYPTION_KEY): %w", err)
	}
	return string(plaintext), nil
}

func (d *DB) migrateLegacyProviderKeys() error {
	rows, err := d.Conn.Query(`SELECT id, api_key FROM providers WHERE api_key != ''`)
	if err != nil {
		return err
	}

	type legacyRow struct {
		id  int64
		key string
	}
	var toEncrypt []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.key); err != nil {
			_ = rows.Close()
			return err
		}
		if !strings.HasPrefix(r.key, encryptedSecretPrefix) {
			toEncrypt = append(toEncrypt, r)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if len(toEncrypt) == 0 {
		return nil
	}

	tx, err := d.Conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, r := range toEncrypt {
		enc, err := d.encryptSecret(r.key)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE providers SET api_key = ? WHERE id = ?`, enc, r.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
