//go:build weftdev

package mail

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// captureDir is set by weft dev, which shows the files in its inbox.
func captureDir() string { return os.Getenv("WEFT_DEV_MAIL") }

func capture(dir string, env envelope) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "X-Weft-Mail-From: %s\r\n", env.from)
	for _, to := range env.to {
		fmt.Fprintf(&buf, "X-Weft-Rcpt-To: %s\r\n", to)
	}
	buf.Write(env.data)

	// CreateTemp makes the file private to this user.
	f, err := os.CreateTemp(dir, ".mail-*")
	if err != nil {
		return fmt.Errorf("mail: development inbox: %w", err)
	}
	defer os.Remove(f.Name())
	_, err = f.Write(buf.Bytes())
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("mail: development inbox: %w", err)
	}
	var random [4]byte
	rand.Read(random[:])
	name := fmt.Sprintf("%020d-%x.eml", time.Now().UnixNano(), random)
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("mail: development inbox: %w", err)
	}
	return nil
}
