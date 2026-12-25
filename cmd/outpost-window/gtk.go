//go:build linux

package main

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The functions of GTK 3 and WebKitGTK 4.1 that are used here, with the types that they have in C. They are looked up while the program runs, so it can be
// built without either of them, also for another architecture. GTK 3 and not 4, because in 4 a program can't say where its window goes.
//
// Only the thread of main can call them. See later.
var (
	gInitCheck              func(argc, argv uintptr) bool
	gMain                   func()
	gMainQuit               func()
	gIdleAdd                func(f, data uintptr) uint32
	gTimeoutAdd             func(ms uint32, f, data uintptr) uint32
	gConnect                func(object uintptr, signal string, f, data, destroyed uintptr, flags int32) uintptr
	gObjectNew              func(kind uintptr, n uint32, names, values unsafe.Pointer) uintptr
	gRefSink                func(object uintptr) uintptr
	gValueInit              func(value unsafe.Pointer, kind uintptr) uintptr
	gValueSetObject         func(value unsafe.Pointer, object uintptr)
	gGet                    func(object uintptr, name string, value unsafe.Pointer)
	gSet                    func(object uintptr, name string, value unsafe.Pointer)
	gValueText              func(value unsafe.Pointer) string
	gValueSetBool           func(value unsafe.Pointer, is bool)
	gValueBool              func(value unsafe.Pointer) bool
	gtkSettings             func() uintptr
	viewBackground          func(view uintptr, color unsafe.Pointer)
	gTypeName               func(object uintptr) string
	gSetProgram             func(string)
	windowNew               func(kind int32) uintptr
	windowTitle             func(window uintptr, title string)
	windowIcon              func(window uintptr, file string, failed uintptr) bool
	windowDecorated         func(window uintptr, on bool)
	windowSkipTaskbar       func(window uintptr, on bool)
	windowSkipPager         func(window uintptr, on bool)
	windowKeepAbove         func(window uintptr, on bool)
	windowFocusOnMap        func(window uintptr, on bool)
	windowResize            func(window uintptr, w, h int32)
	windowLimits            func(window, widget uintptr, limits unsafe.Pointer, which int32)
	windowKind              func(window uintptr, hint int32)
	windowMove              func(window uintptr, x, y int32)
	windowPosition          func(window uintptr, position int32)
	windowUnmaximize        func(window uintptr)
	windowUnminimize        func(window uintptr)
	placeMove               func(place uintptr, x, y, w, h int32)
	placeLimits             func(place uintptr, limits unsafe.Pointer, which int32)
	windowPresent           func(window uintptr, time uint32)
	windowIsActive          func(window uintptr) bool
	windowToken             func(window uintptr, token string)
	containerAdd            func(container, widget uintptr)
	widgetShow              func(widget uintptr)
	widgetHide              func(widget uintptr)
	widgetVisible           func(widget uintptr) bool
	widgetRealize           func(widget uintptr)
	widgetFocus             func(widget uintptr)
	widgetAsk               func(widget uintptr, w, h int32)
	widgetWidth             func(widget uintptr, least, best unsafe.Pointer)
	widgetHeight            func(widget uintptr, least, best unsafe.Pointer)
	widgetWindow            func(widget uintptr) uintptr
	displayDefault          func() uintptr
	displayMonitorAt        func(display uintptr, x, y int32) uintptr
	displayPrimary          func(display uintptr) uintptr
	displayMonitor          func(display uintptr, n int32) uintptr
	displaySeat             func(display uintptr) uintptr
	seatPointer             func(seat uintptr) uintptr
	devicePosition          func(device, screen uintptr, x, y unsafe.Pointer)
	monitorGeometry         func(monitor uintptr, r unsafe.Pointer)
	monitorWorkarea         func(monitor uintptr, r unsafe.Pointer)
	monitorScale            func(monitor uintptr) int32
	serverTime              func(window uintptr) uint32
	contextNew              func() uintptr
	settingsNew             func() uintptr
	viewType                func() uintptr
	contextType             func() uintptr
	settingsType            func() uintptr
	viewLoad                func(view uintptr, html string, base uintptr)
	viewRun                 func(view uintptr, script string, length int, world, source, cancel, done, data uintptr)
	dialogText              func(dialog uintptr) string
	policyIgnore, policyUse func(decision uintptr)
)

const (
	gtk    = "libgtk-3.so.0"
	webkit = "libwebkit2gtk-4.1.so.0"
)

// functions says where each one is.
var functions = []struct {
	library, name string
	to            any
}{
	{gtk, "gtk_init_check", &gInitCheck}, {gtk, "gtk_main", &gMain}, {gtk, "gtk_main_quit", &gMainQuit},
	{gtk, "g_idle_add", &gIdleAdd}, {gtk, "g_timeout_add", &gTimeoutAdd}, {gtk, "g_signal_connect_data", &gConnect},
	{gtk, "g_object_new_with_properties", &gObjectNew}, {gtk, "g_object_ref_sink", &gRefSink}, {gtk, "g_value_init", &gValueInit},
	{gtk, "g_value_set_object", &gValueSetObject}, {gtk, "g_type_name_from_instance", &gTypeName},
	{gtk, "g_set_prgname", &gSetProgram}, {gtk, "g_object_get_property", &gGet}, {gtk, "g_object_set_property", &gSet},
	{gtk, "g_value_get_string", &gValueText}, {gtk, "g_value_set_boolean", &gValueSetBool}, {gtk, "g_value_get_boolean", &gValueBool},
	{gtk, "gtk_settings_get_default", &gtkSettings}, {webkit, "webkit_web_view_set_background_color", &viewBackground},
	{gtk, "gtk_window_new", &windowNew}, {gtk, "gtk_window_set_title", &windowTitle}, {gtk, "gtk_window_set_icon_from_file", &windowIcon}, {gtk, "gtk_window_set_decorated", &windowDecorated},
	{gtk, "gtk_window_set_skip_taskbar_hint", &windowSkipTaskbar}, {gtk, "gtk_window_set_skip_pager_hint", &windowSkipPager},
	{gtk, "gtk_window_set_keep_above", &windowKeepAbove}, {gtk, "gtk_window_set_focus_on_map", &windowFocusOnMap},
	{gtk, "gtk_window_resize", &windowResize}, {gtk, "gtk_window_set_geometry_hints", &windowLimits}, {gtk, "gtk_window_set_type_hint", &windowKind}, {gtk, "gtk_window_move", &windowMove},
	{gtk, "gtk_window_set_position", &windowPosition}, {gtk, "gtk_window_present_with_time", &windowPresent}, {gtk, "gtk_window_is_active", &windowIsActive},
	{gtk, "gtk_window_set_startup_id", &windowToken}, {gtk, "gtk_window_unmaximize", &windowUnmaximize}, {gtk, "gtk_window_deiconify", &windowUnminimize},
	{gtk, "gdk_window_move_resize", &placeMove}, {gtk, "gdk_window_set_geometry_hints", &placeLimits},
	{gtk, "gtk_container_add", &containerAdd}, {gtk, "gtk_widget_show", &widgetShow}, {gtk, "gtk_widget_hide", &widgetHide},
	{gtk, "gtk_widget_get_visible", &widgetVisible}, {gtk, "gtk_widget_realize", &widgetRealize},
	{gtk, "gtk_widget_set_size_request", &widgetAsk}, {gtk, "gtk_widget_get_preferred_width", &widgetWidth}, {gtk, "gtk_widget_get_preferred_height", &widgetHeight},
	{gtk, "gtk_widget_grab_focus", &widgetFocus}, {gtk, "gtk_widget_get_window", &widgetWindow},
	{gtk, "gdk_display_get_default", &displayDefault}, {gtk, "gdk_display_get_monitor_at_point", &displayMonitorAt},
	{gtk, "gdk_display_get_primary_monitor", &displayPrimary}, {gtk, "gdk_display_get_monitor", &displayMonitor},
	{gtk, "gdk_display_get_default_seat", &displaySeat}, {gtk, "gdk_seat_get_pointer", &seatPointer}, {gtk, "gdk_device_get_position", &devicePosition},
	{gtk, "gdk_monitor_get_geometry", &monitorGeometry}, {gtk, "gdk_monitor_get_workarea", &monitorWorkarea},
	{gtk, "gdk_monitor_get_scale_factor", &monitorScale},
	{webkit, "webkit_web_context_new_ephemeral", &contextNew}, {webkit, "webkit_settings_new", &settingsNew},
	{webkit, "webkit_web_view_get_type", &viewType}, {webkit, "webkit_web_context_get_type", &contextType}, {webkit, "webkit_settings_get_type", &settingsType},
	{webkit, "webkit_web_view_load_html", &viewLoad}, {webkit, "webkit_web_view_evaluate_javascript", &viewRun},
	{webkit, "webkit_script_dialog_get_message", &dialogText},
	{webkit, "webkit_policy_decision_ignore", &policyIgnore}, {webkit, "webkit_policy_decision_use", &policyUse},
}

// switches of the web view. All that the page doesn't need is off.
var switches = map[string]bool{
	"developer_extras": false, "html5_local_storage": false, "html5_database": false, "page_cache": false, "webgl": false, "webaudio": false, "media": false,
	"mediasource": false, "media_stream": false, "webrtc": false, "back_forward_navigation_gestures": false,
	"offline_web_application_cache": false, "dns_prefetching": false, "hyperlink_auditing": false, "fullscreen": false,
}

func load() error {
	found := map[string]uintptr{}
	for _, library := range []string{gtk, webkit} {
		handle, err := purego.Dlopen(library, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return err
		}
		found[library] = handle
	}
	for _, f := range functions {
		at, err := purego.Dlsym(found[f.library], f.name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(f.to, at)
	}
	if at, err := purego.Dlsym(found[gtk], "gdk_x11_get_server_time"); err == nil { // a GTK can be without X11
		purego.RegisterFunc(&serverTime, at)
	}
	return nil
}

// object makes one of WebKit with these properties, which it can only have from the start.
func object(kind uintptr, properties []property) uintptr {
	names := make([]*byte, len(properties))
	values := make([]gValue, len(properties))
	for i, p := range properties {
		text := append([]byte(p.name), 0)
		names[i] = &text[0]
		gValueInit(unsafe.Pointer(&values[i]), p.kind)
		gValueSetObject(unsafe.Pointer(&values[i]), p.value)
	}
	made := gObjectNew(kind, uint32(len(properties)), unsafe.Pointer(&names[0]), unsafe.Pointer(&values[0]))
	runtime.KeepAlive(names)
	return made
}

type property struct {
	name        string
	kind, value uintptr
}

// gValue is GValue, which has a type and two unions of 8 bytes.
type gValue struct {
	kind uintptr
	data [2]uint64
}

func quiet(settings uintptr) error {
	handle, err := purego.Dlopen(webkit, purego.RTLD_NOW)
	if err != nil {
		return err
	}
	for name, on := range switches {
		at, err := purego.Dlsym(handle, "webkit_settings_set_enable_"+name)
		if err != nil {
			continue
		}
		var set func(uintptr, bool)
		purego.RegisterFunc(&set, at)
		set(settings, on)
	}
	at, err := purego.Dlsym(handle, "webkit_settings_set_hardware_acceleration_policy")
	if err != nil {
		return fmt.Errorf("the graphics card can't be left out: %w", err)
	}
	var policy func(uintptr, int32)
	purego.RegisterFunc(&policy, at)
	policy(settings, 2) // never
	return nil
}

// Which parts of a geometry count: GDK_HINT_MIN_SIZE and GDK_HINT_MAX_SIZE.
const leastLimit, mostLimit = 1 << 1, 1 << 2

// geometry is GdkGeometry.
type geometry struct {
	minW, minH, maxW, maxH, baseW, baseH, stepW, stepH int32
	minAspect, maxAspect                               float64
	gravity                                            int32
}

// fix gives a window exactly this size. One that can't be resized would keep the largest that it had, because the web view asks for that.
func fix(window uintptr, w, h int32) { fixWith(window, w, h, 0, 0) }

// fixWith is for a window whose frame is a part of it, which counts for its limits and not for its size.
func fixWith(window uintptr, w, h, frameW, frameH int32) {
	allW, allH := w+frameW, h+frameH
	windowLimits(window, 0, unsafe.Pointer(&geometry{minW: allW, minH: allH, maxW: allW, maxH: allH}), leastLimit|mostLimit)
	windowResize(window, w, h)
}

// moveFixed moves a window that is on the screen, together with a new size from fix. GTK would move it at once and only then change its size, so a window that
// gets smaller would be moved as large as it was before. The window manager keeps that on the screen, which puts it too high, and there it stays.
func moveFixed(window uintptr, x, y, w, h int32) {
	place := widgetWindow(window)
	placeLimits(place, unsafe.Pointer(&geometry{minW: w, minH: h, maxW: w, maxH: h}), leastLimit|mostLimit) // GTK says that later too
	placeMove(place, x, y, w, h)
}

// atLeast lets the person give a window any size from this one on.
func atLeast(window uintptr, w, h int32) {
	windowLimits(window, 0, unsafe.Pointer(&geometry{minW: w, minH: h}), leastLimit)
}

// around gives how much larger a window is than the only thing in it, when that has this size.
func around(window, inside uintptr, w, h int32) (int32, int32) {
	least := func(ask func(uintptr, unsafe.Pointer, unsafe.Pointer), widget uintptr) int32 {
		var least, best int32
		ask(widget, unsafe.Pointer(&least), unsafe.Pointer(&best))
		return least
	}
	widgetAsk(inside, w, h)
	defer widgetAsk(inside, -1, -1)
	return least(widgetWidth, window) - least(widgetWidth, inside), least(widgetHeight, window) - least(widgetHeight, inside)
}
