package moha

// pendingFeature reserves a workflow name, not a command or a property ID.
// A reference points to a screen or handler, not proof of hardware support.
// Keep these stubs separate from robotProfiles: they must never generate
// discovery, subscriptions, reads or writes. Remove a stub when its verified
// implementation and model-specific tests land.
type pendingFeature struct {
	key       string
	reference string
}

var pendingFeatures = map[string][]pendingFeature{
	v50Model:      v50Pending,
	lidax800Model: lidax800Pending,
}
