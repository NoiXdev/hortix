package backup

import (
	"fmt"

	"filippo.io/age"
)

// RecipientStrings returns the public strings of recipients, in order, as
// Options.RecipientLines records them in the manifest. A recipient kind
// without a text form is an error: the manifest would not name every key
// the archive is encrypted to.
func RecipientStrings(recipients []age.Recipient) ([]string, error) {
	var out []string
	for i, r := range recipients {
		s, ok := r.(fmt.Stringer)
		if !ok {
			return nil, fmt.Errorf("record recipients: recipient %d has no text form", i)
		}
		out = append(out, s.String())
	}
	return out, nil
}
