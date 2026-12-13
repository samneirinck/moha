package moha

// V50 Ultra (r2582a), v108 workflow references.
var v50Pending = []pendingFeature{
	// Cleaning and routines. Basic vacuum, room, spot and fan controls exist.
	{"zone_clean", "HomePage2_CleanTypeView2"},            // TODO: Validate selected rectangles against the current floor.
	{"add_clean_area", "HomePage2_CleanAddSweepView"},     // TODO: Append areas to a running task.
	{"mop_again", "DirtyDetectPage_index"},                // TODO: Reclean detected dirty areas from a fresh frame.
	{"reclean_missed_areas", "DirtyDetectPage_index:176"}, // TODO: Resolve selected BigArea IDs separately from CleanArea.
	{"room_preferences", "CustomCleanPage_index"},         // TODO: Edit per-room modes, passes and water levels.
	{"room_order", "CustomOrderPage_index"},               // TODO: Persist room cleaning order.
	{"mop_change_order", "MopCleanOrderPage_index:1293"},  // TODO: Verify mop-changing hardware before ordering changes.
	{"cleaning_strategy", "SmartHostSettingPage_index"},   // TODO: Advanced smart-host preferences beyond the mode selector.
	{"carpet_strategy", "CarpetSettingPage_index"},        // TODO: Global and individual carpet behavior beyond boost/priority.
	{"edge_cleaning", "MopScalableSettingPage_index"},     // TODO: Extension and corner-cleaning preferences.
	{"resume_cleaning", "VacuumExtend"},                   // TODO: Breakpoint restart after charging.
	{"remote_control", "RemoteControlPage_index"},         // TODO: Manual driving with session expiry and stop on disconnect.
	{"cleaning_schedule", "TimeTaskPage_index"},           // TODO: List, edit, enable and remove timed tasks by floor.
	{"shortcuts", "VacuumExtend.actionQuickCommand"},      // TODO: List, create, edit, run and remove quick commands.
	{"dnd_periods", "DNDTimeListPage_index"},              // TODO: Multiple quiet periods beyond the first toggle.
	{"cleaning_history", "CleanLogInfo_CleanDetail"},      // TODO: Per-run progress, route, results and cancellation reasons.

	// Saved/live map display and refresh already exist. Map mutations do not.
	{"fast_mapping", "CleanMap.fastMapping"},          // TODO: Create a map without cleaning.
	{"map_while_cleaning", "VacuumExtend.startClean"}, // TODO: Distinguish initial mapping from regular auto-clean.
	{"floor_management", "LDSMapListPage_index"},      // TODO: List, select, rename and remove robot maps.
	{"save_current_map", "LDSMapListPage_index:467"},  // TODO: Establish whether hsm creates or overwrites a map.
	{"temporary_map", "TempMapAreaEditPage_index"},    // TODO: Save, replace or discard a temporary map.
	{"map_backup", "CleanMap.backupMap"},              // TODO: Create and enumerate robot-side backups.
	{"map_restore", "RecoveryMapPage_index"},          // TODO: Preview and restore a selected revision.
	{"wifi_map", "CleanMap.requestWMap"},              // TODO: Request and render the signal layer.
	{"map_3d", "ThreeJSMap_index"},                    // TODO: Render 3D and AR floor information.
	{"room_edit", "LDSMapAreaEditPage_index"},         // TODO: Rename, split and merge rooms; edit floor materials.
	{"map_barriers", "MapVirtualWallPage_index"},      // TODO: Edit virtual walls, no-go and no-mop regions.
	{"map_tracks", "MapVirtualTrackPage_index"},       // TODO: Edit virtual paths.
	{"map_furniture", "FurnitureEditPage_index"},      // TODO: Confirm and edit furniture.
	{"map_carpets", "carpet_CarpetEditPage"},          // TODO: Edit carpet geometry.
	{"map_thresholds", "SillAndRampPage_index"},       // TODO: Edit thresholds and ramps.
	{"hidden_areas", "EditSneakAreaPage_index"},       // TODO: Manage low-clearance areas.
	{"map_suggestions", "HomePage2_index:3420,5450"},  // TODO: Accept or dismiss hidden-area and threshold suggestions.

	// Station actions are not the same as their automatic settings.
	{"station_wash", "VacuumExtend.startBackflush"},        // TODO: Start, pause and resume mop washing.
	{"wash_preferences", "WashMopSettingPage_index"},       // TODO: Wash intervals, temperature and intensity.
	{"mop_drying", "VacuumExtend.startDry"},                // TODO: Start/stop drying and configure automatic drying.
	{"bag_drying", "VacuumExtend.dushBoxBagStartDry"},      // TODO: Manual start/stop independent of the automatic switch.
	{"door_drying", "StationSetPage_DoorDryTimeSetPage"},   // TODO: Check compatible dock and drying options.
	{"auto_empty", "StationSetPage_AutoCollectDustSet"},    // TODO: Manual dust collection and collection frequency.
	{"resume_dust_return", "HomePage2_BaseHomePage:2148"},  // TODO: Resume the paused collection return, not a new empty cycle.
	{"handheld_dust_collection", "HomePage2_index:3625"},   // TODO: Verify separate handheld accessory support.
	{"station_clean", "StationCleanPage_index"},            // TODO: Guided dock cleaning and step status.
	{"water_drain", "DeviceMaintenancePage_index:148,199"}, // TODO: Distinguish both drain variants by station and state.
	{"water_self_check", "WaterInOutSelfCheckPage_index"},  // TODO: Report inlet and outlet self-check results.
	{"low_water_response", "HomePage2_BaseHomePage:3918"},  // TODO: Acknowledge or dismiss the active prompt only.
	{"clear_warning", "VacuumExtend.clearWarn"},            // TODO: Distinguish general and water warnings.
	{"detergent_settings", "DetergentBoxPage_index"},       // TODO: Identify installed detergent boxes and dosing options.
	{"auto_change_mop", "SettingPage_AutoChangeMopSet"},    // TODO: Verify compatible mop mounting options.
	{"consumable_maintenance", "MaterialPage_index"},       // TODO: Remaining accessory lifetimes and confirmed replacement resets.

	// Device, media and privacy-sensitive workflows.
	{"smart_charging", "Battery_index"},                           // TODO: Smart charging schedule beyond the charge ceiling.
	{"device_time_zone", "TimeZonePage_index"},                    // TODO: Read and update the robot time zone.
	{"voice_pack", "VoiceListPage_index"},                         // TODO: List, preview and install supported voice packs.
	{"voice_assistant", "VoiceAssistantPage_index"},               // TODO: Language, wake/response words and voice skills.
	{"assistant_chat", "AIChat_AIChat"},                           // TODO: Identify service requirements for chat and history.
	{"device_messages", "MessageListPage_index"},                  // TODO: Notification preferences and event details.
	{"wifi_management", "RobotWiFiManagePage_index"},              // TODO: Network status and saved network management.
	{"firmware_update", "OTAPage2_index"},                         // TODO: Check availability and track update progress.
	{"matter_link", "MatterLinkPage_index"},                       // TODO: Check commissioning support.
	{"obstacle_recognition", "ObstaclePage_ObstacleSettingPage"},  // TODO: Detection preferences and recognition feedback.
	{"obstacle_gallery", "RecognitivePage_index"},                 // TODO: Opt-in photo review and export.
	{"delete_robot_photo", "RecognitivePage_index:354"},           // TODO: Confirm robot-side deletion separately from local deletion.
	{"pet_care", "PetCareModePage_index"},                         // TODO: Pet detection, hotspots and targeted pet cleaning.
	{"pet_monitoring", "PetMonitoringPage_index"},                 // TODO: Pet search, interactions, recordings and pet album.
	{"video_access", "VideoSettingPage_VideoSecuritySettingPage"}, // TODO: Verify owner authorization and privacy settings.
	{"live_video", "video_BaseMainPage"},                          // TODO: Opt-in live view, audio, lighting and session teardown.
	{"person_follow", "video_BaseMainPage:758"},                   // TODO: Verify active video, consent, mode gate and stopped-state readback.
	{"video_recording", "video_AlbumPage2_index"},                 // TODO: Separate player recordings, robot recordings, snapshots and exports.
	{"cruise_tasks", "video_CruiseTaskPage_index"},                // TODO: Patrol routes, schedules and cruise history.
}
