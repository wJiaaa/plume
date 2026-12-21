package platform

import "testing"

func TestTrackpadSwipeNavigationEnabledDoesNotPanic(t *testing.T) {
	_ = TrackpadSwipeNavigationEnabled()
}
