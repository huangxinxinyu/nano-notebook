package documentrender

// Waiting reports how many requests wait for a render slot.
func (h *ServiceHandler) Waiting() int64 { return h.waiting.Load() }
