// Package plugin implements the generic subprocess plugin transport used by
// MyMediaDB: newline-delimited JSON-RPC 2.0 messages over a child process's
// stdin and stdout. It is a small standard-library host (Client) and plugin
// SDK (Serve) and knows nothing about metadata providers or any other domain
// package; the provider contract built on top of it lives in
// internal/provider/pluginwire and internal/provider/pluginhost.
//
// A plugin executable is started directly, never through a shell and with no
// argument interpolation. Stdin and stdout belong to the protocol; stdout is
// reserved for JSON-RPC messages and the plugin writes logs to stderr, which
// the host drains continuously and forwards to its log sink. There is no
// listening socket and no shared address space. Secrets travel only in the
// configure request over the stdio pipe: never in argv, never in logs and
// never in Status.
//
// Protocol. Every message is one JSON object per line. The first request on a
// fresh process is initialize, carrying {"protocol": N}; the plugin replies
// {"name", "version", "protocol", "capabilities"} and the host rejects a
// reply whose protocol differs from the requested one. Requests are
// multiplexed by numeric id: concurrent calls may be in flight and responses
// may arrive in any order. When the caller's context ends, the host stops
// waiting immediately, forgets the id and sends a cancel notification
// {"id": N}; the plugin cancels the context of that handler. shutdown is the
// last request: the host waits briefly for the reply and the child exit, then
// closes stdin and kills a survivor. Stdin EOF without shutdown is also a
// clean stop.
//
// Configuration timing. initialize only negotiates the protocol and the
// plugin identity; configuration is pushed with configure requests. The host
// sends the effective configuration once right after initialize (through
// ClientConfig.OnStart) and again whenever it changes, so a credential saved
// in the UI applies without restarting the child. A plugin that rejects its
// configuration answers -32011.
//
// Error codes. The standard JSON-RPC range covers protocol faults
// (CodeParseError, CodeInvalidRequest, CodeMethodNotFound,
// CodeInvalidParams, CodeInternalError). CodeIncompatibleProtocol (-32010)
// rejects an unsupported protocol version and CodeConfigError (-32011) reports
// a rejected configuration. CodeTransport (-32090) is synthesized by the host
// when the child dies, its pipe breaks or its output cannot be decoded.
//
// Supervision. The child starts on demand (the first EnsureStarted or Call).
// A crash fails only the in-flight calls; the next call attempts a restart
// after a bounded backoff that doubles up to thirty seconds and resets on a
// successful start. Status reports the state, restart count, last error,
// start time and the manifest returned by initialize.
package plugin
