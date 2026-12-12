//go:build !unix

package installcmd

const supportsOwnership = false

func (in *installer) attributesMatch(string) bool {
	return false
}
