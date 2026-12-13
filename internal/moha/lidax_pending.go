package moha

const lidax800Model = "mova.mower.g2529b"

// LiDAX 800 Ultra (g2529b), v397 workflow references.
var lidax800Pending = []pendingFeature{
	// Mower state and jobs. Do not reuse vacuum property IDs or actions.
	{"mower_status", "mowerInfo"},                      // TODO: Decode battery, charging, operating state and availability.
	{"mission_progress", "getMission"},                 // TODO: Current area, progress, remaining work and route.
	{"mower_faults", "fault_fault_detail_screen"},      // TODO: Multiple faults, recovery advice and acknowledgments.
	{"find_mower", "findBot"},                          // TODO: Confirm mower-specific locate behavior.
	{"task_control", "startControl"},                   // TODO: Start, pause, continue and stop with state confirmation.
	{"return_to_charge", "setBackCharge"},              // TODO: Return, pause return and cancel return.
	{"whole_lawn", "globalMower"},                      // TODO: Mow the whole active lawn.
	{"edge_mowing", "edgeMower"},                       // TODO: Select edges and verify edge preferences.
	{"zone_mowing", "zoneMower"},                       // TODO: Select current map regions and order.
	{"spot_mowing", "spotMower"},                       // TODO: Validate spot areas against the active boundary.
	{"obstacle_mowing", "obstacleMower"},               // TODO: Confirm eligibility for obstacle follow-up work.
	{"manual_mowing", "homepage_manual_mowing"},        // TODO: Verify local presence and manual control requirements.
	{"mowing_preferences", "mowing_setting_index"},     // TODO: Global and per-area height, speed, direction and patterns.
	{"mowing_schedule", "schedule_edit_schedule_task"}, // TODO: List, edit, enable, run and remove plans.
	{"resume_cut", "schedule_resume_cut_setting"},      // TODO: Breakpoint data and resume policy.
	{"work_log", "settings_work_log_log_detail"},       // TODO: Task history, tracks, exceptions and linked media.

	// Map reads and construction are different workflows.
	{"map_list", "getMapList"},                         // TODO: Verify MAPL versus FETCH for the installed firmware.
	{"map_info", "getMapInfo"},                         // TODO: Decode MAPI metadata and dock position.
	{"map_data", "getMapData"},                         // TODO: Verify MAPD versus chunked FETCH and validate complete frames.
	{"map_display", "map3d_index"},                     // TODO: Render 2D, 3D and real-scene layers with live tracks.
	{"mapping_precheck", "calibration_check"},          // TODO: Verify positioning, calibration and readiness before mapping.
	{"manual_mapping", "map_builder_ctrl_map_builder"}, // TODO: Trace map and area start, close, cancel and finalize separately.
	{"auto_mapping", "startAutoBuild"},                 // TODO: Automatic boundary discovery, progress and cancellation.
	{"map_exploration", "startExplore"},                // TODO: Explore, mark exclusions, pause and exit.
	{"map_learning", "startLearningMap"},               // TODO: Track learning and localization status.
	{"map_management", "map_list_index"},               // TODO: Select, locate, rename, expand, clear and delete maps.
	{"map_backup_restore", "getMapBackData"},           // TODO: List backups and verify restore completion.
	{"area_editor", "createAreaStartPoint"},            // TODO: Draw, close, rename, split, merge and delete areas.
	{"boundary_editor", "updateAreaBoundary"},          // TODO: Adjust borders, erase sections and resolve overlaps.
	{"edge_editor", "editCustomEdge"},                  // TODO: Edit custom edges and mowing offsets.
	{"path_editor", "createPathStartPoint"},            // TODO: Edit connections and path behavior.
	{"forbidden_areas", "editForbiddenShape"},          // TODO: Edit exclusion geometry and convert trapped points or obstacles.
	{"obstacle_exceptions", "editNotObsShape"},         // TODO: Review and manage non-obstacle regions.
	{"cleaning_point", "setCleanPoint"},                // TODO: Configure and navigate to a maintenance point.

	// Environment, power and maintenance.
	{"rain_protection", "settings_rain_protect_rain_protect"},                      // TODO: Sensor readings, rain delay and calibration.
	{"weather_protection", "settings_weatherAndRainProtect_weatherAndRainProtect"}, // TODO: Distinguish forecast rules from local rain sensing.
	{"grass_protection", "settings_protect_grass_index"},                           // TODO: Grass protection preferences.
	{"path_avoidance", "settings_path_avoid_obs_index"},                            // TODO: Obstacle avoidance and low-speed preferences.
	{"quiet_hours", "settings_not_disturb_not_disturb"},                            // TODO: Read and update do-not-disturb windows.
	{"battery_health", "getBatInfo"},                                               // TODO: Health, production date and current power.
	{"charging_preferences", "settings_charge_index"},                              // TODO: Charging windows, low-power, smart and eco policies.
	{"maintenance", "settings_maintain_consume_maintain"},                          // TODO: Consumable status, service guidance and replacement resets.
	{"self_check", "getSelfCheck"},                                                 // TODO: Report device self-check results.
	{"lights", "settings_light_index"},                                             // TODO: Lighting preferences.
	{"voice", "settings_voice_voice_screen"},                                       // TODO: Language, voice packs, preview and volume.
	{"notifications", "settings_notification_index"},                               // TODO: Message preferences.
	{"time_zone", "setTimeZone"},                                                   // TODO: Robot-local time zone for schedules.

	// Positioning, connectivity and owner-only features.
	{"rtk_pairing", "pair_rtk_index"},                       // TODO: Base discovery, pairing, checking and removal.
	{"rtk_modes", "switchRTKMode"},                          // TODO: Verify base versus network RTK availability.
	{"rtk_calibration", "rtkCalibration"},                   // TODO: Calibration, signal quality and moved-base recovery.
	{"rtk_upgrade", "settings_network_rtk_upgrade"},         // TODO: Base firmware version and upgrade status.
	{"network_status", "netDiagnostics"},                    // TODO: Wi-Fi, LTE, signal strength, remote service and offline diagnostics.
	{"wifi_management", "settings_network_wifi_management"}, // TODO: Saved network management.
	{"mower_upgrade", "settings_upgrade_upgrade_screen"},    // TODO: Firmware availability and progress.
	{"owner_pin", "settings_modify_pin_modify_pin"},         // TODO: Verify owner authorization for PIN management.
	{"anti_theft", "settings_anti_theft_anti_theft"},        // TODO: Owner-only location, alerts and lock status.
	{"obstacle_review", "obstacle_index"},                   // TODO: Opt-in obstacle history and image review.
	{"live_video", "video_TxMainPage_index"},                // TODO: Verify authorization and session lifecycle.
	{"media_album", "video_TxMainPage_album"},               // TODO: Photos, recordings, previews and work-log media.
	{"point_cruise", "startCruisePoint"},                    // TODO: Select a patrol point and estimate duration.
	{"edge_cruise", "startCruiseSide"},                      // TODO: Select patrol edges and estimate duration.
}
