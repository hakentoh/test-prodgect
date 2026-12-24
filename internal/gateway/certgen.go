package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rf4server/internal/config"
)

// EnsureCert 确保存在 TLS 证书；缺失时自动生成自签名证书（SAN 覆盖登录域名/本机及检测到的局域网内网 IP）。
func EnsureCert(certFile, keyFile, loginDomain string) error {
	return EnsureCertForHost(certFile, keyFile, loginDomain, "")
}

// EnsureCertForHost 在 EnsureCert 基础上额外把 advertiseHost（若为内网 IP）纳入证书 IP SAN。
func EnsureCertForHost(certFile, keyFile, loginDomain, advertiseHost string) error {
	if certFile != "" && keyFile != "" {
		if _, err := os.Stat(certFile); err == nil {
			if _, err := os.Stat(keyFile); err == nil {
				return nil // 已存在
			}
		}
	}
	if certFile == "" || keyFile == "" {
		return fmt.Errorf("未配置证书路径")
	}
	if err := os.MkdirAll(filepath.Dir(certFile), 0o755); err != nil {
		return err
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}

	dnsSeen := make(map[string]struct{})
	var dnsNames []string
	for _, d := range []string{loginDomain, "api.rf4game.ru", "api.rf4game.com", "localhost"} {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		key := strings.ToLower(d)
		if _, ok := dnsSeen[key]; ok {
			continue
		}
		dnsSeen[key] = struct{}{}
		dnsNames = append(dnsNames, d)
	}

	ipSeen := make(map[string]struct{})
	var ipAddrs []net.IP
	addIP := func(ip net.IP) {
		if ip == nil {
			return
		}
		key := ip.String()
		if _, ok := ipSeen[key]; ok {
			return
		}
		ipSeen[key] = struct{}{}
		ipAddrs = append(ipAddrs, ip)
	}
	addIP(net.ParseIP("127.0.0.1"))
	addIP(net.ParseIP("::1"))
	for _, lanIP := range config.LocalLANIPs() {
		addIP(lanIP)
	}
	if adv := strings.Trim(strings.TrimSpace(advertiseHost), "[]"); adv != "" {
		if ip := net.ParseIP(adv); ip != nil && config.IsLocalOrLANIP(ip) {
			addIP(ip)
		}
	}

	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: loginDomain},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddrs,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certFile, certPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		return err
	}
	return nil
}
