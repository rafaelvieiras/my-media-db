package pluginhost

import "github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"

// capabilityTable maps each optional provider capability to its wire name and
// facade bit. The order matches gen_facade.go.
var capabilityTable = []struct {
	name string
	bit  uint8
}{
	{pluginwire.CapabilityCollection, 0},
	{pluginwire.CapabilityAlternativeTitles, 1},
	{pluginwire.CapabilitySeries, 2},
	{pluginwire.CapabilitySeriesRich, 3},
	{pluginwire.CapabilityTvdbCross, 4},
	{pluginwire.CapabilitySimilar, 5},
	{pluginwire.CapabilityPerson, 6},
	{pluginwire.CapabilityIDResolver, 7},
}

// capabilityMask turns the manifest capability names into a bit mask.
// Unknown names are ignored so a newer plugin can advertise capabilities this
// host version does not implement yet.
func capabilityMask(names []string) uint8 {
	byName := make(map[string]uint8, len(capabilityTable))
	for _, c := range capabilityTable {
		byName[c.name] = c.bit
	}
	var mask uint8
	for _, name := range names {
		if bit, ok := byName[name]; ok {
			mask |= 1 << bit
		}
	}
	return mask
}
