package auth

// Refresh renews a session token before it expires.
func Refresh(token string) string {
	return renewSessionToken(token)
}
