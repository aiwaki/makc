package patterns

// ReadyLine is emitted once by a live observer when explicitly requested.
// It contains no observations and is not part of the match stream.
const ReadyLine = `{"ready":true}`

// ArmedLine confirms that observation has begun at a fresh cursor position.
const ArmedLine = `{"armed":true}`
