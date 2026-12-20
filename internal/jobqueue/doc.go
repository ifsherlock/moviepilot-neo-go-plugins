// Package jobqueue implements a durable, bounded plugin-private task queue.
//
// Lifecycle: New validates positive limits and loads DataDir/jobqueue before
// starting a fixed pool. Capacity counts queued jobs and all handlers still
// executing (including cancelled handlers). A nonempty key identifies one job
// across kinds, states and restarts; empty keys create independent jobs.
// Queued jobs run in creation order. Attempt counts starts, not admissions.
//
// State transitions: queued -> running -> completed/failed; Cancel persists
// queued/running -> cancelled before signalling the handler. Only failed or
// cancelled jobs whose old handler has exited can Retry -> queued. Late reports
// and late results cannot overwrite cancellation or a later attempt.
//
// Close and parent context cancellation stop admission and signal every handler.
// Close waits for all workers; handlers must honour context and must not call
// Close themselves. Interrupted active jobs become queued; queued jobs remain
// queued. Explicitly cancelled jobs stay cancelled. Reads work after shutdown.
// Call Close even after parent cancellation to join workers and collect errors.
//
// Each state change writes a 0600 temporary JSON file in the same private
// directory, syncs and closes it, then renames it over the job record. Unix also
// syncs the containing directory. Filesystem rename/flush guarantees apply; use
// a local filesystem and one Queue owner per DataDir. No host database is used.
// Disk commit precedes in-memory publication. A storage error stops all workers
// and is returned by the triggering operation, subsequent mutations and Close.
// Get/List expose the last committed state when asynchronous persistence fails.
//
// On restart, running records become queued; terminal records are retained.
// Corrupt records and insufficient recovery capacity make New fail explicitly.
// Uncommitted temporary files are ignored. A handler may run again after a
// process crash, so external effects must be idempotent. This is at-least-once
// execution, not exactly-once effects. History and keys are retained until the
// plugin owner removes records while the queue is stopped.
package jobqueue
