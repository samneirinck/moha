package moha

// MQTT Vacuum Camera uses the second topic component as its room-store
// key and the last as its settings key. A two-component base keeps them equal.
func valetudoTopic(robotID, property string) string {
	return "moha-map/" + robotID + "/" + property
}

func valetudoStateTopic(robotID string) string { return valetudoTopic(robotID, "$state") }

func valetudoMapPublication(robotID string, payload []byte) publication {
	return publication{valetudoTopic(robotID, "MapData/map-data"), string(payload), true}
}

func valetudoMapPublications(robotID string, payload, segments []byte) []publication {
	return []publication{
		{valetudoTopic(robotID, "MapData/segments"), string(segments), true},
		valetudoMapPublication(robotID, payload),
	}
}

// Remove retained data from the old three-component camera base on upgrade.
func legacyValetudoClear(robotID string) []publication {
	return []publication{
		{robotStateTopic(robotID, "$state"), "", true},
		{robotStateTopic(robotID, "MapData/segments"), "", true},
		{robotStateTopic(robotID, "MapData/map-data"), "", true},
	}
}
