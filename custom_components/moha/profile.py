"""V50 v108 properties and action allowlists. Never infer writes by brand."""

DOMAIN = "moha"
V50 = "mova.vacuum.r2582a"
BASE = {
    (2, 1): ("vacuum", "Activity", ""),
    (2, 2): ("fault_code", "Fault code", ""),
    (3, 1): ("battery", "Battery", "%"),
    (3, 2): ("charging_status", "Charging status", ""),
    (4, 7): ("task_status_code", "Task status code", ""),
    (4, 25): ("dock_status", "Dock status", ""),
}
DUST_ENABLE = (15, 3)
SILENT_DRY = (28, 27)
SENSORS = {
    (4, 1): ("work_mode_code", "Work mode code", ""),
    (4, 2): ("cleaning_time", "Cleaning time", "min"),
    (4, 63): ("cleaning_progress", "Cleaning progress", "%"),
    (4, 3): ("cleaned_area", "Cleaned area", "m²"),
    (4, 4): ("suction_code", "Suction level code", ""),
    (4, 6): ("water_box_status", "Water box status code", ""),
    (4, 18): ("extended_fault", "Extended fault code", ""),
    (4, 20): ("relocation_status", "Relocation status code", ""),
    (4, 35): ("warning_code", "Warning code", ""),
    (4, 41): ("low_water_warning", "Low water warning code", ""),
    (5, 1): ("dnd_status", "Do not disturb status code", ""),
    (7, 1): ("volume", "Volume", "%"),
    (6, 7): ("multi_map_state", "Multi-map state code", ""),
    (9, 1): ("main_brush_hours", "Main brush time left", "h"),
    (9, 2): ("main_brush_life", "Main brush life", "%"),
    (10, 1): ("side_brush_hours", "Side brush time left", "h"),
    (10, 2): ("side_brush_life", "Side brush life", "%"),
    (11, 1): ("filter_life", "Filter life", "%"),
    (11, 2): ("filter_hours", "Filter time left", "h"),
    (16, 1): ("sensor_life", "Sensor maintenance life", "%"),
    (16, 2): ("sensor_hours", "Sensor maintenance time left", "h"),
    (30, 1): ("wheel_hours", "Wheel maintenance time left", "h"),
    (30, 2): ("wheel_life", "Wheel maintenance life", "%"),
    (12, 1): ("first_clean", "First clean", "timestamp"),
    (12, 2): ("total_cleaning_time", "Total cleaning time", "min"),
    (12, 3): ("cleaning_count", "Cleaning count", ""),
    (12, 4): ("total_cleaned_area", "Total cleaned area", "m²"),
    DUST_ENABLE: ("auto_empty_mode", "Auto-empty mode", ""),
    (15, 5): ("dust_collection_status", "Dust collection status code", ""),
    (18, 1): ("mop_pad_life", "Mop pad life", "%"),
    (18, 2): ("mop_pad_hours", "Mop pad time left", "h"),
    (27, 1): ("clean_tank_status", "Clean water tank status code", ""),
    (27, 2): ("dirty_tank_status", "Dirty water tank status code", ""),
    (27, 3): ("dust_bag_status", "Dust bag status code", ""),
    (27, 4): ("detergent_status", "Detergent status code", ""),
    (27, 5): ("drain_status", "Water drain status code", ""),
    (27, 9): ("tank_install_status", "Tank installation status code", ""),
    (27, 15): ("hot_water_status", "Hot water status code", ""),
    (27, 17): ("bag_drying_time_left", "Dust bag drying time left", "s"),
    (27, 18): ("bag_drying_status", "Dust bag drying status code", ""),
    (31, 1): ("scale_inhibitor_days", "Scale inhibitor time left", "d"),
    (31, 2): ("scale_inhibitor_life", "Scale inhibitor life", "%"),
}
MOP_PAD_ATTACHED = (4, 53)
BINARY_SENSORS = {
    (4, 11): ("resume_cleaning_enabled", "Resume cleaning after charging", ""),
    (4, 33): ("carpet_detection_enabled", "Carpet detection", ""),
    (4, 34): ("automatic_mop_washing_enabled", "Automatic mop washing", ""),
    (4, 45): ("auto_mount_mop_enabled", "Automatic mop pad mounting", ""),
    MOP_PAD_ATTACHED: ("mop_pad_attached", "Mop pad attached", ""),
    SILENT_DRY: ("silent_drying", "Silent drying", ""),
}
MODE = (4, 23)
SMART = (4, 50)
CUSTOM = (4, 26)
WETNESS = (28, 1)
DND = (5, 4)
DND_TIME_FIELDS = {"st": "dnd_start", "et": "dnd_end"}
DRYING = (4, 40)
TASK = (4, 7)
FAN = (4, 4)
VOLUME = (7, 1)
# No options means a switch. Numeric values are protocol codes, not UI indexes.
SETTINGS = {
    MODE: (
        "cleaning_mode",
        "Cleaning mode",
        {0: "Vacuum and mop", 1: "Mop", 2: "Vacuum", 3: "Mop after vacuuming"},
    ),
    (4, 27): ("child_lock", "Child lock", None),
    (4, 26): ("customized_cleaning", "Customized room cleaning", None),
    (4, 12): ("carpet_boost", "Carpet boost", None),
    (28, 2): ("clean_carpets_first", "Clean carpets first", None),
    (4, 37): ("auto_add_detergent", "Automatic detergent", None),
    (28, 22): ("smart_mop_washing", "Smart mop washing", None),
    (28, 48): ("dust_bag_drying", "Automatic dust bag drying", None),
    (28, 14): ("dnd_pause_resume", "DND: Prevent cleaning from resuming", None),
    (28, 15): ("dnd_disable_auto_empty", "DND: Disable auto-empty", None),
    (28, 16): ("dnd_reduce_volume", "DND: Reduce volume", None),
    (5, 4): ("dnd", "Do not disturb (first period)", None),
    (4, 50): (
        "cleangenius",
        "CleanGenius",
        {0: "Off", 1: "Routine cleaning", 2: "Deep cleaning"},
    ),
    (28, 1): (
        "mop_wetness",
        "Mop wetness",
        {5: "Slightly dry", 16: "Moist", 27: "Wet"},
    ),
    (4, 40): (
        "drying_time",
        "Mop drying duration",
        {1: "1 hour", 2: "2 hours", 3: "3 hours", 4: "4 hours"},
    ),
    (28, 47): (
        "battery_charge_limit",
        "Battery charge limit",
        {80: "80%", 90: "90%", 100: "100%"},
    ),
}
PROPERTIES = BASE | SENSORS | BINARY_SENSORS | SETTINGS
FANS = ["quiet", "standard", "strong", "turbo"]
ACTIONS = {
    "start": (2, 1),
    "pause": (2, 2),
    "stop": (4, 2),
    "return_to_base": (3, 1),
    "locate": (7, 1),
}
