package backup

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
)

func sampleBody() Body {
	return Body{
		Rev:        3,
		DeviceID:   "dev-1",
		DeviceName: "笔记本",
		UpdatedAt:  1700000000000,
		Payload: Payload{
			Settings: model.DefaultSettings(),
			Points: []model.AccessPoint{
				{ID: "a", Name: "接入点 A", Server: "vpn.example.com", Port: 443, Username: "u1"},
			},
			Secrets:    map[string]string{"pw:a": "s3cret"},
			Meta:       map[string]int64{"a": 1700000000000},
			Tombstones: map[string]int64{},
		},
	}
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	raw, env, err := Encrypt("口令-1234", sampleBody())
	if err != nil {
		t.Fatalf("加密失败：%v", err)
	}
	if env.Schema != Schema || env.Product != Product {
		t.Fatalf("信封头部不对：%+v", env)
	}
	if env.Points != 1 || env.DeviceName != "笔记本" {
		t.Fatalf("明文元数据不对：%+v", env)
	}
	// 明文里不能出现密码。
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "vpn.example.com") {
		t.Fatal("密文文件里出现了明文内容")
	}

	body, decoded, err := Decrypt("口令-1234", raw)
	if err != nil {
		t.Fatalf("解密失败：%v", err)
	}
	if decoded.Rev != 3 || body.Payload.Secrets["pw:a"] != "s3cret" {
		t.Fatalf("解密结果不对：%+v", body)
	}
	if len(body.Payload.Points) != 1 || body.Payload.Points[0].Server != "vpn.example.com" {
		t.Fatalf("接入点没还原：%+v", body.Payload.Points)
	}
}

func TestDecryptRejectsWrongPassphrase(t *testing.T) {
	raw, _, err := Encrypt("right", sampleBody())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Decrypt("wrong", raw); !errors.Is(err, ErrBadPassphrase) {
		t.Fatalf("错误口令应返回 ErrBadPassphrase，实际 %v", err)
	}
}

func TestDecryptRejectsTamperedHeader(t *testing.T) {
	raw, _, err := Encrypt("pass", sampleBody())
	if err != nil {
		t.Fatal(err)
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	// 把版本号改小，AAD 对不上，必须解不开。
	env.Rev = 1
	tampered, _ := json.Marshal(env)
	if _, _, err := Decrypt("pass", tampered); err == nil {
		t.Fatal("头部被改过仍然解开了")
	}
}

func TestDecryptRejectsUnknownSchema(t *testing.T) {
	raw, _, _ := Encrypt("pass", sampleBody())
	var env Envelope
	_ = json.Unmarshal(raw, &env)
	env.Schema = 99
	tampered, _ := json.Marshal(env)
	if _, _, err := Decrypt("pass", tampered); !errors.Is(err, ErrSchema) {
		t.Fatalf("未知版本应返回 ErrSchema，实际 %v", err)
	}
}

func TestEncryptRequiresPassphrase(t *testing.T) {
	if _, _, err := Encrypt("   ", sampleBody()); err == nil {
		t.Fatal("空口令应该被拒绝")
	}
}

func TestDeriveKeyIsStableForSameSalt(t *testing.T) {
	salt := "AAAAAAAAAAAAAAAAAAAAAA=="
	params := KDFParams{Name: kdfArgon2id, M: argonMemory, T: argonTime, P: argonThreads, Salt: salt}
	first, err := DeriveKey("same", params)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := DeriveKey("same", params)
	if string(first) != string(second) {
		t.Fatal("同参数派生结果应一致")
	}
	other, _ := DeriveKey("other", params)
	if string(first) == string(other) {
		t.Fatal("不同口令不应派生出同一密钥")
	}
}

func TestDeriveKeyRejectsAbsurdParams(t *testing.T) {
	// 参数必须原样参与派生，不能偷偷调大（那会让旧备份解不开），
	// 但明显恶意的参数要拒绝，免得被拖到 OOM。
	absurd := KDFParams{Name: kdfArgon2id, M: 4 * 1024 * 1024, T: 3, P: 1,
		Salt: "AAAAAAAAAAAAAAAAAAAAAA=="}
	if _, err := DeriveKey("x", absurd); !errors.Is(err, ErrSchema) {
		t.Fatalf("超大的内存参数应被拒绝，实际 %v", err)
	}
	bad := KDFParams{Name: "pbkdf2", M: argonMemory, T: 3, P: 1, Salt: "AAAAAAAAAAAAAAAAAAAAAA=="}
	if _, err := DeriveKey("x", bad); !errors.Is(err, ErrSchema) {
		t.Fatalf("不认识的 KDF 应被拒绝，实际 %v", err)
	}
}
