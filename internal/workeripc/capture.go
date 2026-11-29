package workeripc

// Capture DNS mapping limits are part of the contract between the Hub's capture
// adapter and a session that produces synthetic aliases. The worker keeps the
// same bounds in third_party/zju-connect/internal/desktop/capture_alias.go;
// changing one side without the other must stay visible in review.
const (
	// MaxCaptureAliases bounds one mapped DNS answer batch.
	MaxCaptureAliases = 32
	// MaxCaptureAliasTTL is the longest lifetime an alias may advertise.
	MaxCaptureAliasTTL = 60
	// CaptureAliasExpiryMarginSeconds keeps platform records slightly longer
	// than the DNS TTL they serve.
	CaptureAliasExpiryMarginSeconds = 2
	// CaptureAliasRetireGraceSeconds is how long a platform record remains
	// reserved after its stored expiration.
	CaptureAliasRetireGraceSeconds = 9
	// CaptureAliasReuseDelaySeconds is the complete delay after an advertised
	// TTL before a synthetic address may identify a different destination.
	CaptureAliasReuseDelaySeconds = CaptureAliasExpiryMarginSeconds + CaptureAliasRetireGraceSeconds
)
