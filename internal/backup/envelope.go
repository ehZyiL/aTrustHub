// Package backup 把本地配置与密钥打包成一份加密快照，写到本地滚动备份和
// WebDAV 远端，并在多台设备之间做三方合并。
//
// 设计取舍：
//   - 服务器一律不可信，所以整包加密，明文只留列表要显示的元数据。
//   - 配置只有几十个接入点，按整包 + 三方合并处理，不上 CRDT。
//   - 密钥由用户口令经 Argon2id 派生，不设口令就无法跨设备解密。
package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	// Schema 是信封格式版本，改结构时加一，读到时不认识就拒绝而不是猜。
	Schema = 1
	// Product 参与 AAD，防止把别的产品的包塞进来。
	Product = "connect-hub"

	algAESGCM    = "A256GCM"
	kdfArgon2id  = "argon2id"
	saltLen      = 16
	keyLen       = 32
	argonMemory  = 64 * 1024 // KiB，约 64 MiB
	argonTime    = 3
	argonThreads = 1
)

// ErrBadPassphrase 表示口令解不开这份密文，也可能意味着密文被改过。
var ErrBadPassphrase = errors.New("口令不正确或备份文件已损坏")

// ErrSchema 表示信封版本不是本客户端认识的版本。
var ErrSchema = fmt.Errorf("备份格式版本不受支持")

// KDFParams 是派生密钥的参数，随信封明文存放，换机器也要能复现。
type KDFParams struct {
	Name string `json:"name"`
	M    uint32 `json:"m"`
	T    uint32 `json:"t"`
	P    uint8  `json:"p"`
	Salt string `json:"salt"`
}

// Envelope 是落盘的完整文件：明文头 + 密文本体。
// 明文里只放列表页要显示的东西，内容和口令都进密文。
type Envelope struct {
	Schema     int       `json:"schema"`
	Product    string    `json:"product"`
	DeviceID   string    `json:"deviceId,omitempty"`
	DeviceName string    `json:"deviceName,omitempty"`
	Rev        int64     `json:"rev"`
	UpdatedAt  int64     `json:"updatedAt"`
	Conflicts  int       `json:"conflicts,omitempty"`
	Points     int       `json:"points,omitempty"`
	KDF        KDFParams `json:"kdf"`
	Alg        string    `json:"alg"`
	Ciphertext string    `json:"ciphertext"`
}

// DeriveKey 用 Argon2id 把口令变成 32 字节密钥。
func DeriveKey(passphrase string, params KDFParams) ([]byte, error) {
	if params.Name != kdfArgon2id {
		return nil, fmt.Errorf("%w：kdf %q", ErrSchema, params.Name)
	}
	salt, err := base64.StdEncoding.DecodeString(params.Salt)
	if err != nil || len(salt) < 8 {
		return nil, fmt.Errorf("%w：salt 无效", ErrSchema)
	}
	// 参数必须原样参与派生，任何「顺手调大」都会让旧备份解不开。
	// 所以这里只做合法性检查，超范围直接拒绝，避免被恶意文件拖到 OOM。
	memory, t, p := params.M, params.T, params.P
	if memory < 8*1024 || memory > 1024*1024 {
		return nil, fmt.Errorf("%w：kdf 内存参数越界", ErrSchema)
	}
	if t < 1 || t > 16 {
		return nil, fmt.Errorf("%w：kdf 迭代次数越界", ErrSchema)
	}
	if p < 1 || p > 32 {
		return nil, fmt.Errorf("%w：kdf 并行度越界", ErrSchema)
	}
	return argon2.IDKey([]byte(passphrase), salt, t, memory, p, keyLen), nil
}

func aad(schema int, product string, rev int64) []byte {
	return []byte(fmt.Sprintf("%d|%s|%d", schema, product, rev))
}

func seal(key []byte, nonce, plaintext, additional []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, additional), nil
}

func open(key, nonce, ciphertext, additional []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out, err := gcm.Open(nil, nonce, ciphertext, additional)
	if err != nil {
		return nil, ErrBadPassphrase
	}
	return out, nil
}

// Encrypt 把负载封成信封信封字节。
func Encrypt(passphrase string, body Body) ([]byte, Envelope, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, Envelope{}, errors.New("备份口令不能为空")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, Envelope{}, err
	}
	params := KDFParams{Name: kdfArgon2id, M: argonMemory, T: argonTime, P: argonThreads,
		Salt: base64.StdEncoding.EncodeToString(salt)}
	key, err := DeriveKey(passphrase, params)
	if err != nil {
		return nil, Envelope{}, err
	}

	body.Schema = Schema
	plaintext, err := json.Marshal(body)
	if err != nil {
		return nil, Envelope{}, err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, Envelope{}, err
	}
	sealed, err := seal(key, nonce, plaintext, aad(Schema, Product, body.Rev))
	if err != nil {
		return nil, Envelope{}, err
	}
	// nonce 拼在密文前面，信封里就不再单列一个字段。
	payload := append(nonce, sealed...)

	env := Envelope{
		Schema:     Schema,
		Product:    Product,
		DeviceID:   body.DeviceID,
		DeviceName: body.DeviceName,
		Rev:        body.Rev,
		UpdatedAt:  body.UpdatedAt,
		Conflicts:  len(body.Payload.Conflicts),
		Points:     len(body.Payload.Points),
		KDF:        params,
		Alg:        algAESGCM,
		Ciphertext: base64.StdEncoding.EncodeToString(payload),
	}
	raw, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, Envelope{}, err
	}
	return raw, env, nil
}

// Decrypt 校验明文头并解出负载。头被改过（比如 rev 被调小）会在 AAD 上失败。
func Decrypt(passphrase string, raw []byte) (Body, Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Body{}, Envelope{}, fmt.Errorf("备份文件不是合法 JSON：%w", err)
	}
	if env.Schema != Schema {
		return Body{}, Envelope{}, fmt.Errorf("%w：%d", ErrSchema, env.Schema)
	}
	if env.Product != Product {
		return Body{}, Envelope{}, fmt.Errorf("%w：product %q", ErrSchema, env.Product)
	}
	if env.Alg != algAESGCM {
		return Body{}, Envelope{}, fmt.Errorf("%w：alg %q", ErrSchema, env.Alg)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil || len(payload) <= 12 {
		return Body{}, env, errors.New("备份密文已损坏")
	}
	key, err := DeriveKey(passphrase, env.KDF)
	if err != nil {
		return Body{}, env, err
	}
	plaintext, err := open(key, payload[:12], payload[12:], aad(env.Schema, env.Product, env.Rev))
	if err != nil {
		return Body{}, env, err
	}
	var body Body
	if err := json.Unmarshal(plaintext, &body); err != nil {
		return Body{}, env, errors.New("备份内容无法解析")
	}
	if body.Rev != env.Rev || body.Schema != env.Schema {
		return Body{}, env, errors.New("备份头部与内容不一致")
	}
	return body, env, nil
}

// nowString 只给探测文件名用，不参与任何加密。
func nowString() string {
	return time.Now().Format("20060102T150405.000000")
}
