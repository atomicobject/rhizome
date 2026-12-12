# Renewed certificates can share a name. Pass codesign the fingerprint from security find-identity.
/"Developer ID Application: / && !developer { developer = $2 }
/"Apple Development: / && !fallback { fallback = $2 }
END { if (developer || fallback) print (developer ? developer : fallback) }
