package joinconfig

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return publicKey, privateKey
}

func testCertificate(t *testing.T, now time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "api.rf4game.ru"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"api.rf4game.ru", "api.rf4game.com"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func testConfig(t *testing.T, now time.Time) Config {
	t.Helper()
	cfg, err := NewConfig("192.0.2.10", 8443, "cn", "RF4_TEST", testCertificate(t, now), now)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestSealOpenRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	publicKey, privateKey := testKey(t)
	want := testConfig(t, now)
	data, err := Seal(want, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(data, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "192.0.2.10" || got.Port != 8443 || got.Region != "CN" || got.ServerName != "RF4_TEST" {
		t.Fatalf("配置字段不一致: %+v", got)
	}
	wantPEM, _ := want.CertificatePEM()
	gotPEM, _ := got.CertificatePEM()
	if !bytes.Equal(wantPEM, gotPEM) || got.CertSHA256 != want.CertSHA256 {
		t.Fatal("证书内容或哈希不一致")
	}
}

func TestOpenRejectsTamperedPayloadAndWrongKey(t *testing.T) {
	now := time.Now()
	publicKey, privateKey := testKey(t)
	data, err := Seal(testConfig(t, now), privateKey)
	if err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(data, []byte(`"port":8443`), []byte(`"port":9443`), 1)
	if bytes.Equal(data, tampered) {
		t.Fatal("测试载荷未找到端口字段")
	}
	if _, err := Open(tampered, publicKey); err == nil {
		t.Fatal("篡改后的载荷不应通过验签")
	}
	otherPublic, _ := testKey(t)
	if _, err := Open(data, otherPublic); err == nil {
		t.Fatal("错误公钥不应通过验签")
	}
}

func TestValidateRejectsInvalidFields(t *testing.T) {
	now := time.Now()
	base := testConfig(t, now)
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"schema", func(c *Config) { c.Schema = 2 }},
		{"host", func(c *Config) { c.Host = "https://example.test" }},
		{"port", func(c *Config) { c.Port = 65536 }},
		{"region", func(c *Config) { c.Region = "CHN" }},
		{"issued_at", func(c *Config) { c.IssuedAt = now.Add(time.Hour) }},
		{"cert_hash", func(c *Config) { c.CertSHA256 = "00" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mutate(&cfg)
			if err := cfg.Validate(now); err == nil {
				t.Fatalf("非法配置被接受: %+v", cfg)
			}
		})
	}
}

func TestEnsurePrivateKeyPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "certs", "join-config.key")
	first, err := EnsurePrivateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := EnsurePrivateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("第二次加载生成了不同私钥")
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Fatalf("私钥文件未持久化: info=%v err=%v", info, err)
	}
	encoded := EncodePublicKey(first.Public().(ed25519.PublicKey))
	decoded, err := DecodePublicKey(encoded)
	if err != nil || !bytes.Equal(decoded, first.Public().(ed25519.PublicKey)) {
		t.Fatalf("公钥编码回环失败: %v", err)
	}
}

func TestLoginHostPort(t *testing.T) {
	cases := []struct {
		listen, advertise, wantHost string
		wantPort                    int
	}{
		{":8443", "8.138.41.75", "8.138.41.75", 8443},
		{"127.0.0.1:443", "", "127.0.0.1", 443},
		{"[::]:9341", "rf4.example.test", "rf4.example.test", 9341},
	}
	for _, tc := range cases {
		host, port, err := LoginHostPort(tc.listen, tc.advertise)
		if err != nil || host != tc.wantHost || port != tc.wantPort {
			t.Fatalf("LoginHostPort(%q, %q) = %q, %d, %v", tc.listen, tc.advertise, host, port, err)
		}
	}
	if _, _, err := LoginHostPort("bad", "127.0.0.1"); err == nil {
		t.Fatal("非法监听地址应报错")
	}
}
