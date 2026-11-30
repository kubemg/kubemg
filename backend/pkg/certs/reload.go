package certs

import (
	"crypto/tls"
	"sync"
	"time"
)

// reloadTTL is how long a loaded certificate is reused before the files are
// read again. A renewal writes new files, and an operator who does so expects
// the new certificate to be served within this window without a restart.
const reloadTTL = 5 * time.Minute

// Reloader returns a GetCertificate callback that re-reads certFile and keyFile
// on the first TLS handshake after reloadTTL has elapsed since the last
// successful read. The loaded certificate is cached between reloads, so a
// file-system read does not happen on every handshake.
//
// If the files cannot be read on a reload attempt, the previous certificate is
// kept: a cert-manager renewal that temporarily removes the old file before
// writing the new one must not take the listener down. If no certificate has
// ever been loaded successfully the error is returned, because there is nothing
// to fall back to.
func Reloader(certFile, keyFile string) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	var (
		mu       sync.RWMutex
		cached   *tls.Certificate
		loadedAt time.Time
	)
	return func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		mu.RLock()
		if cached != nil && time.Since(loadedAt) < reloadTTL {
			cert := cached
			mu.RUnlock()
			return cert, nil
		}
		mu.RUnlock()

		mu.Lock()
		defer mu.Unlock()
		// Re-check after acquiring the write lock: another goroutine may have
		// reloaded while we waited.
		if cached != nil && time.Since(loadedAt) < reloadTTL {
			return cached, nil
		}

		loaded, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			if cached != nil {
				// Keep serving the last good certificate rather than refusing
				// connections during a renewal window.
				return cached, nil
			}
			return nil, err
		}
		cached = &loaded
		loadedAt = time.Now()
		return cached, nil
	}
}
