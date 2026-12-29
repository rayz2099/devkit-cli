// Package wifi 管理局域网 AP。
package wifi

// Provider 按设备隔离会话。
type Provider interface {
	Login(password string) error
	Read(resource string) (any, error)
	Capabilities() map[string][]string
	Apply(resource string, fields map[string]string) error
}
