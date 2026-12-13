package moha

func valetudoStateTopic(robotID string) string { return robotStateTopic(robotID, "$state") }

func valetudoMapPublications(robotID string, payload, segments []byte) []publication {
	return []publication{
		{robotStateTopic(robotID, "MapData/segments"), string(segments), true},
		{robotStateTopic(robotID, "MapData/map-data"), string(payload), true},
	}
}
