package notify

import "fmt"

// FormatNoticeSubject renders a plain subject line for an account notice.
func FormatNoticeSubject(kind, subjectID string) string {
	return fmt.Sprintf("[%s] account update %s", kind, subjectID)
}
