package runner

import "slices"

// ObserveSecretRequest records only pending incoming request metadata. A
// subsequent lifecycle event with no sender removes the request. This cache
// is per daemon and is cleared by a global gap in the update stream.
func (e *Events) ObserveSecretRequest(request SecretChatRequest) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.secretRequests = slices.DeleteFunc(e.secretRequests, func(item SecretChatRequest) bool {
		return item.ID == request.ID
	})
	if request.From > 0 {
		e.secretRequests = slices.Insert(e.secretRequests, 0, request)
		if len(e.secretRequests) > 100 {
			e.secretRequests = slices.Delete(e.secretRequests, 100, len(e.secretRequests))
		}
	}
}

func (e *Events) recentSecretRequests(limit int) []SecretChatRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]SecretChatRequest{}, e.secretRequests[:min(limit, len(e.secretRequests))]...)
}
