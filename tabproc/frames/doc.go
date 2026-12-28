// Package frames transports RGBA pixels in two acknowledged shared slots.
// The caller owns the mapping and keeps it alive until all users finish.
// Construct a new producer and consumer when replacing a layout; the first
// publication is complete. Retry Release after acknowledgements if a slot
// is busy; busy slots remain intact.
// Accept returns shared pixels: copy them before acknowledging the slot.
package frames
