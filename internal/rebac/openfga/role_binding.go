package openfga

import (
	"encoding/base64"
	"strconv"
)

// RoleBindingID encodes the resource and business-role UIDs without an
// ambiguous separator. The length marks where the first encoded UID ends;
// base64url keeps arbitrary UTF-8 UIDs safe inside an OpenFGA object ID.
func RoleBindingID(resourceID, roleID string) string {
	resource := encodedUID(resourceID)
	role := encodedUID(roleID)
	return strconv.Itoa(len(resource)) + "_" + resource + role
}

// encodedUID keeps external stable UIDs opaque even when they contain syntax
// characters used by OpenFGA object/user strings (for example ':' or '#').
func encodedUID(uid string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(uid))
}
