package keepalive

import "crypto/sha256"
import "encoding/hex"

// sha256Sum 返回十六进制摘要（放在单独文件，避免主文件堆 import）。
func sha256Sum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
