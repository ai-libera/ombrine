// Package wire carries bounded request, reply and stream messages.
// The twelve-byte header contains little-endian kind, flags and request ID.
// Stream credit is a four-byte little-endian byte count with flag bit 4;
// stream data uses Reply|More and termination uses Reply (optionally Error).
// Both peers must configure the same Window. A stream body must be closed.
// Handlers must return when Canceled or the connection is closed.
// Request IDs must strictly increase on each connection (a peer that
// reuses or lowers one fails the connection): a late reply or credit of a
// retired request can then never be taken for a newer one. A cancel is
// always answered with a terminal message, so callers can retire calls.
package wire
