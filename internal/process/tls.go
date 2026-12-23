package process

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// TLSOptions controls TLS certificate loading or self-signed generation for the gateway proxy.
type TLSOptions struct {
	Enabled     bool
	SelfSigned  bool
	CertFile    string
	KeyFile     string
	SNI         string
	PublishHost string
	CertDir     string // e.g. data/certs
	ReadOnly    bool   // Reuse an existing certificate without generating or replacing files.
}

// LoadOrGenerateTLSConfig returns a TLS config (MinVersion TLS 1.2) and the leaf certificate's
// lowercase SHA-256 hex fingerprint. When opts.Enabled is false, it returns (nil, "", nil).
func LoadOrGenerateTLSConfig(opts TLSOptions) (cfg *tls.Config, fingerprintSHA256 string, err error) {
	if !opts.Enabled {
		return nil, "", nil
	}

	certFile := strings.TrimSpace(opts.CertFile)
	keyFile := strings.TrimSpace(opts.KeyFile)
	if certFile != "" || keyFile != "" {
		if certFile == "" || keyFile == "" {
			return nil, "", errors.New("TLS 证书文件和私钥文件必须同时配置")
		}
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, "", fmt.Errorf("加载 TLS 证书/私钥失败: %w", err)
		}
		fp, err := certFingerprintSHA256(&cert)
		if err != nil {
			return nil, "", err
		}
		return &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}, fp, nil
	}

	if !opts.SelfSigned {
		return nil, "", errors.New("TLS 已启用，但未配置证书/私钥文件且未启用自签名证书")
	}

	certDir := strings.TrimSpace(opts.CertDir)
	if certDir == "" {
		return nil, "", errors.New("启用自签名 TLS 时必须指定证书目录")
	}
	wantIPs, wantDNS := collectDesiredSANs(opts.PublishHost, opts.SNI)
	certPath := filepath.Join(certDir, "server.crt")
	keyPath := filepath.Join(certDir, "server.key")

	cert, err := loadReusableSelfSigned(certPath, keyPath, wantIPs, wantDNS)
	if err == nil {
		fp, fpErr := certFingerprintSHA256(&cert)
		if fpErr != nil {
			return nil, "", fpErr
		}
		return &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}, fp, nil
	}
	if opts.ReadOnly {
		return nil, "", err
	}

	cert, fp, err := generateAndPersistSelfSigned(certPath, keyPath, opts, wantIPs, wantDNS)
	if err != nil {
		return nil, "", err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}, fp, nil
}

func certFingerprintSHA256(cert *tls.Certificate) (string, error) {
	if cert == nil || len(cert.Certificate) == 0 {
		return "", errors.New("TLS 证书为空")
	}
	if cert.Leaf == nil {
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return "", fmt.Errorf("解析 TLS 叶子证书失败: %w", err)
		}
		cert.Leaf = leaf
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return hex.EncodeToString(sum[:]), nil
}

func collectDesiredSANs(hosts ...string) ([]net.IP, []string) {
	ipSet := make(map[netip.Addr]struct{})
	dnsSet := make(map[string]struct{})

	add := func(raw string) {
		h := normalizeSANHost(raw)
		if h == "" {
			return
		}
		if addr, err := netip.ParseAddr(h); err == nil {
			addr = addr.Unmap()
			if addr.IsUnspecified() {
				return
			}
			ipSet[addr] = struct{}{}
			return
		}
		dnsSet[strings.ToLower(h)] = struct{}{}
	}

	add("127.0.0.1")
	add("::1")
	add("localhost")
	for _, h := range hosts {
		add(h)
	}

	ips := make([]net.IP, 0, len(ipSet))
	addrs := make([]netip.Addr, 0, len(ipSet))
	for a := range ipSet {
		addrs = append(addrs, a)
	}
	slices.SortFunc(addrs, func(a, b netip.Addr) int {
		return a.Compare(b)
	})
	for _, a := range addrs {
		ips = append(ips, net.IP(a.AsSlice()))
	}

	dns := make([]string, 0, len(dnsSet))
	for d := range dnsSet {
		dns = append(dns, d)
	}
	slices.Sort(dns)
	return ips, dns
}

func normalizeSANHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.TrimPrefix(strings.TrimSuffix(s, "]"), "[")
	return strings.TrimSpace(s)
}

func loadReusableSelfSigned(certPath, keyPath string, wantIPs []net.IP, wantDNS []string) (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, err
	}
	if len(cert.Certificate) == 0 {
		return tls.Certificate{}, errors.New("empty certificate")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.Add(24*time.Hour).After(leaf.NotAfter) {
		return tls.Certificate{}, errors.New("certificate expired or nearing expiration")
	}
	if !certCoversSANs(leaf, wantIPs, wantDNS) {
		return tls.Certificate{}, errors.New("certificate does not cover requested SANs")
	}
	cert.Leaf = leaf
	return cert, nil
}

func certCoversSANs(leaf *x509.Certificate, wantIPs []net.IP, wantDNS []string) bool {
	haveIPs := make(map[netip.Addr]struct{}, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		if a, ok := netip.AddrFromSlice(ip); ok {
			haveIPs[a.Unmap()] = struct{}{}
		}
	}
	for _, ip := range wantIPs {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			return false
		}
		if _, found := haveIPs[a.Unmap()]; !found {
			return false
		}
	}
	haveDNS := make(map[string]struct{}, len(leaf.DNSNames))
	for _, d := range leaf.DNSNames {
		haveDNS[strings.ToLower(strings.TrimSpace(d))] = struct{}{}
	}
	for _, d := range wantDNS {
		if _, found := haveDNS[strings.ToLower(d)]; !found {
			return false
		}
	}
	return true
}

func generateAndPersistSelfSigned(certPath, keyPath string, opts TLSOptions, wantIPs []net.IP, wantDNS []string) (tls.Certificate, string, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("生成 ECDSA P-256 私钥失败: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("生成证书序列号失败: %w", err)
	}

	cn := normalizeSANHost(opts.SNI)
	if cn == "" {
		cn = normalizeSANHost(opts.PublishHost)
	}
	if cn == "" {
		cn = "tsubasa-manager"
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: cn,
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           wantIPs,
		DNSNames:              wantDNS,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("生成自签名证书失败: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("编码私钥失败: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	dir := filepath.Dir(certPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("创建证书目录失败: %w", err)
	}
	if err := writeFileAtomicWithMode(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("写入自签名私钥失败: %w", err)
	}
	if err := writeFileAtomicWithMode(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("写入自签名证书失败: %w", err)
	}

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("加载新生成的 TLS 证书失败: %w", err)
	}
	fp, err := certFingerprintSHA256(&cert)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	return cert, fp, nil
}

func writeFileAtomicWithMode(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tls-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmpName, path); err2 != nil {
			return err
		}
	}
	cleanup = false
	return nil
}
