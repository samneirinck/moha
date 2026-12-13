package moha

const v50Model = "mova.vacuum.r2582a"

var v50Sensors = []scalarSensor{
	{4, 1, "work_mode_code", "Work mode code", ""},
	{4, 2, "cleaning_time", "Cleaning time", "min"}, {4, 3, "cleaned_area", "Cleaned area", "m²"},
	{4, 4, "suction_code", "Suction level code", ""}, {4, 6, "water_box_status", "Water box status code", ""},
	{4, 18, "extended_fault", "Extended fault code", ""}, {4, 20, "relocation_status", "Relocation status code", ""},
	{4, 35, "warning_code", "Warning code", ""}, {4, 41, "low_water_warning", "Low water warning code", ""},
	{5, 1, "dnd_status", "Do not disturb status code", ""}, {7, 1, "volume", "Volume", "%"},
	{6, 7, "multi_map_state", "Multi-map state code", ""},
	{9, 1, "main_brush_hours", "Main brush time left", "h"}, {9, 2, "main_brush_life", "Main brush life", "%"},
	{10, 1, "side_brush_hours", "Side brush time left", "h"}, {10, 2, "side_brush_life", "Side brush life", "%"},
	{11, 1, "filter_life", "Filter life", "%"}, {11, 2, "filter_hours", "Filter time left", "h"},
	{16, 1, "sensor_life", "Sensor maintenance life", "%"}, {16, 2, "sensor_hours", "Sensor maintenance time left", "h"},
	{30, 1, "wheel_hours", "Wheel maintenance time left", "h"}, {30, 2, "wheel_life", "Wheel maintenance life", "%"},
	{12, 1, "first_clean", "First clean", "timestamp"}, {12, 2, "total_cleaning_time", "Total cleaning time", "min"},
	{12, 3, "cleaning_count", "Cleaning count", ""}, {12, 4, "total_cleaned_area", "Total cleaned area", "m²"},
	{15, 5, "dust_collection_status", "Dust collection status code", ""},
	{27, 1, "clean_tank_status", "Clean water tank status code", ""}, {27, 2, "dirty_tank_status", "Dirty water tank status code", ""},
	{27, 3, "dust_bag_status", "Dust bag status code", ""}, {27, 4, "detergent_status", "Detergent status code", ""},
	{27, 5, "drain_status", "Water drain status code", ""}, {27, 9, "tank_install_status", "Tank installation status code", ""},
	{27, 15, "hot_water_status", "Hot water status code", ""}, {27, 17, "bag_drying_time_left", "Dust bag drying time left (raw)", ""},
	{27, 18, "bag_drying_status", "Dust bag drying status code", ""},
}
