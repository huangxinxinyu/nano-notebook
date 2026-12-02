package agentcatalog

// DefaultRelease is the release a Control Plane, Worker or evaluation runs
// when NANO_AGENT_RELEASE is unset. It must be the newest nano.default
// release: a release added without moving this pin never runs anywhere.
const DefaultRelease = "nano.default@63"
