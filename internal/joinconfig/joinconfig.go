// Package joinconfig 定义并验证一键加入启动器的运行时配置。
//
// 网关用独立于 HTTPS 证书的 Ed25519 私钥签名；启动器只信任随包或本地
// 引导配置中的公钥。这样轮换 HTTPS 证书不需要重新发布客户端，同时避免
// 把未经认证的下载内容安装到系统证书存储。
package joinconfig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	Schema       = 1
	EndpointPath = "/.well-known/rf4-join.json"
	MaxCertBytes = 64 << 10
)

// Config 是签名载荷。Certificate 为 PEM 公钥证书的 Base64，不包含私钥。
type Config struct {
	Schema      int       `json:"schema"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	Region      string    `json:"region"`
	ServerName  string    `json:"server_name,omitempty"`
	Certificate string    `json:"certificate"`
	CertSHA256  string    `json:"cert_sha256"`
	IssuedAt    time.Time `json:"issued_at"`
}

// Envelope 保留 Config 的原始 JSON 字节，签名与传输层重新序列化结果无关。
type Envelope struct {
	Schema    int             `json:"schema"`
	Config    json.RawMessage `json:"config"`
	Signature string          `json:"signature"`
	KeyID     string          `json:"key_id"`
}

// NewConfig 从网关当前配置和正在服务的 TLS 证书构造载荷。
func NewConfig(host string, port int, region, serverName string, certPEM []byte, now time.Time) (Config, error) {
	if _, err := ParseCertificate(certPEM); err != nil {
		return Config{}, err
	}
	sum := sha256.Sum256(certPEM)
	cfg := Config{
		Schema:      Schema,
		Host:        strings.TrimSpace(host),
		Port:        port,
		Region:      strings.ToUpper(strings.TrimSpace(region)),
		ServerName:  strings.TrimSpace(serverName),
		Certificate: base64.StdEncoding.EncodeToString(certPEM),
		CertSHA256:  hex.EncodeToString(sum[:]),
		IssuedAt:    now.UTC(),
	}
	if err := cfg.Validate(now); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate 校验地址、区域、证书内容/有效期与证书哈希。
func (c Config) Validate(now time.Time) error {
	if c.Schema != Schema {
		return fmt.Errorf("不支持的配置 schema: %d", c.Schema)
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " \t\r\n/\\?#@") {
		return fmt.Errorf("无效的服务器地址: %q", c.Host)
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("无效的服务器端口: %d", c.Port)
	}
	if len(c.Region) != 2 {
		return fmt.Errorf("无效的区域代码: %q", c.Region)
	}
	if c.IssuedAt.IsZero() || c.IssuedAt.After(now.Add(5*time.Minute)) {
		return errors.New("配置签发时间无效")
	}
	certPEM, err := c.CertificatePEM()
	if err != nil {
		return err
	}
	cert, err := ParseCertificate(certPEM)
	if err != nil {
		return err
	}
	if now.Before(cert.NotBefore.Add(-5 * time.Minute)) {
		return errors.New("证书尚未生效")
	}
	if !now.Before(cert.NotAfter) {
		return errors.New("证书已过期")
	}
	sum := sha256.Sum256(certPEM)
	if !strings.EqualFold(c.CertSHA256, hex.EncodeToString(sum[:])) {
		return errors.New("证书 SHA256 不匹配")
	}
	return nil
}

// CertificatePEM 解码并限制证书大小，避免异常响应占用过多内存。
func (c Config) CertificatePEM() ([]byte, error) {
	if c.Certificate == "" {
		return nil, errors.New("配置缺少证书")
	}
	if len(c.Certificate) > base64.StdEncoding.EncodedLen(MaxCertBytes) {
		return nil, errors.New("证书数据超出大小限制")
	}
	data, err := base64.StdEncoding.DecodeString(c.Certificate)
	if err != nil {
		return nil, fmt.Errorf("证书 Base64 无效: %w", err)
	}
	if len(data) == 0 || len(data) > MaxCertBytes {
		return nil, errors.New("证书数据为空或超出大小限制")
	}
	return data, nil
}

// ParseCertificate 只接受 PEM 编码的单个 X.509 证书。
func ParseCertificate(data []byte) (*x509.Certificate, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("不是有效的单个 PEM 证书")
	}
	return x509.ParseCertificate(block.Bytes)
}

// Seal 用私钥签名配置并输出可独立传输的 JSON 信封。
func Seal(cfg Config, privateKey ed25519.PrivateKey) ([]byte, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("Ed25519 私钥无效")
	}
	payload, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	envelope := Envelope{
		Schema:    Schema,
		Config:    payload,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, payload)),
		KeyID:     KeyID(privateKey.Public().(ed25519.PublicKey)),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("序列化签名信封失败: %w", err)
	}
	return data, nil
}

// Open 先验证信封 schema、密钥标识和 Ed25519 签名，再解析配置。
func Open(data []byte, publicKey ed25519.PublicKey) (Config, error) {
	if len(data) > 1<<20 {
		return Config{}, errors.New("签名信封超出大小限制")
	}
	if len(publicKey) != ed25519.PublicKeySize {
		return Config{}, errors.New("Ed25519 公钥无效")
	}
	var envelope Envelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return Config{}, fmt.Errorf("解析签名信封失败: %w", err)
	}
	if envelope.Schema != Schema {
		return Config{}, fmt.Errorf("不支持的签名信封 schema: %d", envelope.Schema)
	}
	if envelope.KeyID != KeyID(publicKey) {
		return Config{}, errors.New("签名密钥标识与信任公钥不匹配")
	}
	signature, err := base64.StdEncoding.DecodeString(envelope.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return Config{}, errors.New("签名数据无效")
	}
	if !ed25519.Verify(publicKey, envelope.Config, signature) {
		return Config{}, errors.New("配置签名验证失败")
	}
	var cfg Config
	if err := json.Unmarshal(envelope.Config, &cfg); err != nil {
		return Config{}, fmt.Errorf("解析已签名配置失败: %w", err)
	}
	if err := cfg.Validate(time.Now()); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// EncodePublicKey 输出便于放入 join.json/命令行的 Base64 原始公钥。
func EncodePublicKey(publicKey ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(publicKey)
}

// DecodePublicKey 解析 Base64 原始 Ed25519 公钥。
func DecodePublicKey(encoded string) (ed25519.PublicKey, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("配置公钥 Base64 无效: %w", err)
	}
	if len(data) != ed25519.PublicKeySize {
		return nil, errors.New("配置公钥长度无效")
	}
	return ed25519.PublicKey(data), nil
}

// KeyID 是公钥 SHA256 指纹，用于日志和缓存隔离。
func KeyID(publicKey ed25519.PublicKey) string {
	sum := sha256.Sum256(publicKey)
	return hex.EncodeToString(sum[:])
}

// EnsurePrivateKey 读取持久化 PKCS#8 Ed25519 私钥；不存在时以排他方式创建。
func EnsurePrivateKey(path string) (ed25519.PrivateKey, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("配置签名私钥路径为空")
	}
	if key, err := readPrivateKey(path); err == nil {
		return key, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("创建配置签名密钥目录失败: %w", err)
	}
	_, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, fmt.Errorf("生成配置签名密钥失败: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, fmt.Errorf("序列化配置签名私钥失败: %w", err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return readPrivateKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("创建配置签名私钥失败: %w", err)
	}
	if n, err := file.Write(data); err != nil || n != len(data) {
		_ = file.Close()
		if err == nil {
			err = io.ErrShortWrite
		}
		return nil, fmt.Errorf("写入配置签名私钥失败: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("关闭配置签名私钥失败: %w", err)
	}
	return privateKey, nil
}

func readPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("配置签名私钥不是有效的单个 PKCS#8 PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("解析配置签名私钥失败: %w", err)
	}
	privateKey, ok := key.(ed25519.PrivateKey)
	if !ok || len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("配置签名私钥不是 Ed25519")
	}
	return privateKey, nil
}

// LoginHostPort 从监听地址和广播主机推导客户端应连接的登录地址。
func LoginHostPort(listenAddr, advertiseHost string) (string, int, error) {
	host := strings.TrimSpace(advertiseHost)
	_, portText, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return "", 0, fmt.Errorf("登录监听地址无效: %w", err)
	}
	if host == "" {
		host, _, err = net.SplitHostPort(strings.TrimSpace(listenAddr))
		if err != nil || host == "" {
			return "", 0, errors.New("无法确定客户端登录主机")
		}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("登录端口无效: %q", portText)
	}
	return host, port, nil
}
