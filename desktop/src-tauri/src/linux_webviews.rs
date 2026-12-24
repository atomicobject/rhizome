//! GTK owns Linux webview layout. Wry's Wayland set_bounds does not position
//! views created in Tauri's default GtkBox, so they must share an overlay host.
use gtk::{
    gdk, glib,
    glib::translate::{IntoGlib, ToGlibPtr},
    prelude::*,
};
use std::cell::Cell;
use tauri::{Rect, Webview};

pub fn mount_shell(shell: &Webview) -> tauri::Result<()> {
    shell.with_webview(|platform| {
        let widget = platform.inner();
        break_ipc_cycle(&widget);
        forward_pinch(&widget);
        let parent = widget.parent().expect("shell GTK parent");
        let parent = parent.downcast::<gtk::Box>().expect("Tauri GTK box");
        for child in parent.children() {
            if let Ok(bar) = child.downcast::<gtk::MenuBar>() {
                prepare_hidden_menu(&bar);
            }
        }
        if let Some(window) = widget
            .toplevel()
            .and_then(|w| w.downcast::<gtk::Window>().ok())
        {
            // Run app accelerators before WebKit's focused-widget key handler.
            window.connect_key_press_event(|window, event| {
                if activate_shortcut(window, *event.keyval(), event.state()) {
                    gtk::glib::Propagation::Stop
                } else {
                    gtk::glib::Propagation::Proceed
                }
            });
        }
        let host = gtk::Overlay::new();
        parent.remove(&widget);
        host.add(&widget);
        parent.pack_start(&host, true, true, 0);
        host.show();
    })
}

pub fn mount_overlay(view: &Webview) -> tauri::Result<()> {
    view.with_webview(|platform| {
        let widget = platform.inner();
        let parent = widget.parent().expect("overlay GTK parent");
        if parent.is::<gtk::Overlay>() {
            return;
        }
        let parent = parent.downcast::<gtk::Box>().expect("Tauri GTK box");
        let host = parent
            .children()
            .into_iter()
            .find_map(|child| child.downcast::<gtk::Overlay>().ok())
            .expect("shell overlay host");
        forward_pinch(&widget);
        break_ipc_cycle(&widget);
        parent.remove(&widget);
        widget.set_halign(gtk::Align::Fill);
        widget.set_valign(gtk::Align::Fill);
        // Overlay children do not constrain the window's minimum size.
        widget.set_size_request(1, 1);
        host.add_overlay(&widget);
        host.set_overlay_pass_through(&widget, false);
    })
}

pub fn layout(content: &Webview, bounds: Rect) -> tauri::Result<()> {
    // DOM CSS pixels and GTK widget allocations use the same logical units;
    // do not apply the monitor's physical scale a second time.
    let position = bounds.position.to_logical::<i32>(1.0);
    content.with_webview(move |platform| {
        let widget = platform.inner();
        widget.set_margin_start(position.x.max(0));
        widget.set_margin_top(position.y.max(0));
        // The content region extends to the bottom/right. GTK follows window
        // resizing immediately, even before the shell's next layout report.
        widget.set_margin_end(0);
        widget.set_margin_bottom(0);
    })
}

/// wry's GTK IPC handler connects `script-message-received` on the WebView's
/// `UserContentManager` with a strong ref to the WebView, forming a GObject
/// reference cycle that keeps each closed window's `WebKitWebProcess` and GPU
/// handles alive. Disconnecting that signal on widget destroy breaks the cycle.
fn break_ipc_cycle(view: &impl IsA<gtk::Widget>) {
    let Some(manager) = view.property::<Option<glib::Object>>("user-content-manager") else {
        return;
    };
    let Some(signal) = glib::subclass::SignalId::lookup("script-message-received", manager.type_())
    else {
        return;
    };
    let manager = manager.downgrade();
    view.connect_destroy(move |_| {
        if let Some(manager) = manager.upgrade() {
            // SAFETY: `manager` is a live GObject and only `G_SIGNAL_MATCH_ID` is set.
            unsafe {
                glib::gobject_ffi::g_signal_handlers_disconnect_matched(
                    manager.to_glib_none().0,
                    glib::gobject_ffi::G_SIGNAL_MATCH_ID,
                    signal.into_glib(),
                    0,
                    std::ptr::null_mut(),
                    std::ptr::null_mut(),
                    std::ptr::null_mut(),
                );
            }
        }
    });
}

/// WebKit magnifies the whole page on a touchpad pinch, before the page hears
/// of it. Send the page Ctrl+wheel instead, as Chromium does, so a canvas under
/// the pointer zooms itself.
fn forward_pinch(view: &impl IsA<gtk::Widget>) {
    let last_scale = Cell::new(1.0);
    view.connect_event(move |view, event| {
        let Some(pinch) = event.downcast_ref::<gdk::EventTouchpadPinch>() else {
            return glib::Propagation::Proceed;
        };
        let raw = pinch.as_ref();
        let delta_y = match raw.phase as i32 {
            // Too small to see, but WebKit drops a zero: it puts the page's
            // guard (page::PINCH_GUARD) in place before the first movement.
            gdk::ffi::GDK_TOUCHPAD_GESTURE_PHASE_BEGIN => 0.001,
            gdk::ffi::GDK_TOUCHPAD_GESTURE_PHASE_UPDATE => {
                wheel_steps(raw.scale / last_scale.get(), view.allocated_height())
            }
            _ => return glib::Propagation::Stop,
        };
        last_scale.set(raw.scale);
        let mut wheel = gdk::Event::new(gdk::EventType::Scroll);
        wheel.set_device(event.device().as_ref());
        wheel.set_source_device(event.source_device().as_ref());
        if let Some(scroll) = wheel.downcast_mut::<gdk::EventScroll>() {
            let scroll = scroll.as_mut();
            // The event owns its window and releases it when dropped.
            scroll.window = event.window().to_glib_full();
            scroll.time = raw.time;
            (scroll.x, scroll.y) = (raw.x, raw.y);
            (scroll.x_root, scroll.y_root) = (raw.x_root, raw.y_root);
            scroll.state = gdk::ModifierType::CONTROL_MASK.bits();
            scroll.direction = gdk::ffi::GDK_SCROLL_SMOOTH;
            scroll.delta_y = delta_y;
        }
        view.event(&wheel);
        glib::Propagation::Stop
    });
}

/// The wheel movement that makes a page scale by `ratio`. Pages scale by
/// exp(-deltaY / 100), and WebKitGTK turns one step into height^(2/3) pixels.
fn wheel_steps(ratio: f64, height: i32) -> f64 {
    if !ratio.is_finite() || ratio <= 0.0 {
        return 0.0;
    }
    -100.0 * ratio.ln() / f64::from(height.max(1)).powf(2.0 / 3.0)
}

/// The number pad's keys, and `+` typed as Shift+`=`, stand for the main ones.
fn main_key(key: u32, modifiers: gdk::ModifierType) -> (u32, gdk::ModifierType) {
    use gdk::keys::constants;
    match gdk::keys::Key::from(key) {
        constants::plus => (*constants::equal, modifiers - gdk::ModifierType::SHIFT_MASK),
        constants::KP_Add => (*constants::equal, modifiers),
        constants::KP_Subtract => (*constants::minus, modifiers),
        constants::KP_0 => (*constants::_0, modifiers),
        _ => (key, modifiers),
    }
}

fn activate_shortcut(window: &gtk::Window, key: u32, modifiers: gtk::gdk::ModifierType) -> bool {
    use gtk::gdk::{keys::constants, ModifierType};
    let modifiers = modifiers & gtk::accelerator_get_default_mod_mask();
    let (key, modifiers) = main_key(key, modifiers);
    let lower = gtk::gdk::keys::Key::from(key).to_lower();
    // Let the focused editor implement its own select/copy/paste/undo history.
    // Every other key still needs a matching registered accelerator to stop.
    if modifiers == ModifierType::CONTROL_MASK
        && [
            constants::a,
            constants::c,
            constants::v,
            constants::x,
            constants::y,
            constants::z,
        ]
        .contains(&lower)
    {
        return false;
    }
    gtk::accel_groups_activate(window, *lower, modifiers)
}

fn prepare_hidden_menu(bar: &gtk::MenuBar) {
    // GTK normally requires mapped ancestors before activating a menu item.
    // The registered menu is deliberately hidden; only sensitivity should
    // gate its accelerators. The window's accel group still owns dispatch.
    fn allow_shortcuts(widget: &gtk::Widget) {
        if let Some(item) = widget.downcast_ref::<gtk::MenuItem>() {
            item.connect_can_activate_accel(|item, _| item.is_sensitive());
            if let Some(submenu) = item.submenu() {
                allow_shortcuts(&submenu);
            }
        }
        // The menu can gain items while the window is open: Quit Completely
        // comes and goes with its setting. GTK reports those as inserts.
        if let Some(menu) = widget.downcast_ref::<gtk::Menu>() {
            menu.connect_insert(|_, child, _| allow_shortcuts(child));
        }
        if let Some(container) = widget.downcast_ref::<gtk::Container>() {
            for child in container.children() {
                allow_shortcuts(&child);
            }
        }
    }
    allow_shortcuts(bar.upcast_ref());
    // GtkWindow::show_all must not bring the menu row back on terminal opens.
    bar.set_no_show_all(true);
    bar.hide();
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::rc::Rc;

    #[test]
    fn a_pinch_scales_a_page_by_the_same_ratio_at_any_height() {
        for height in [300, 823, 2160] {
            for ratio in [0.5, 0.99, 1.0, 1.01, 2.0] {
                let delta_y = wheel_steps(ratio, height) * f64::from(height).powf(2.0 / 3.0);
                assert!(((-delta_y * 0.01).exp() - ratio).abs() < 1e-9);
            }
        }
        for broken in [0.0, -1.0, f64::NAN, f64::INFINITY] {
            assert_eq!(wheel_steps(broken, 823), 0.0);
        }
    }

    #[test]
    fn every_way_to_type_a_zoom_key_reaches_its_shortcut() {
        use gdk::{keys::constants, ModifierType};
        let ctrl = ModifierType::CONTROL_MASK;
        let shift = ctrl | ModifierType::SHIFT_MASK;
        for (key, modifiers, expected) in [
            (constants::equal, ctrl, constants::equal),
            (constants::plus, shift, constants::equal),
            (constants::plus, ctrl, constants::equal),
            (constants::KP_Add, ctrl, constants::equal),
            (constants::KP_Subtract, ctrl, constants::minus),
            (constants::KP_0, ctrl, constants::_0),
        ] {
            assert_eq!(main_key(*key, modifiers), (*expected, ctrl));
        }
        assert_eq!(main_key(*constants::O, shift), (*constants::O, shift));
    }

    #[test]
    fn hidden_menu_keeps_shortcuts_and_respects_disabled_items() {
        if std::env::var("RZM_GTK_SHORTCUT_TEST").as_deref() != Ok("1") {
            return;
        }
        gtk::init().expect("native GTK display");
        let window = gtk::Window::new(gtk::WindowType::Toplevel);
        let container = gtk::Box::new(gtk::Orientation::Vertical, 0);
        window.add(&container);
        let group = gtk::AccelGroup::new();
        window.add_accel_group(&group);
        let bar = gtk::MenuBar::new();
        container.pack_start(&bar, false, false, 0);
        let file = gtk::MenuItem::with_label("File");
        let submenu = gtk::Menu::new();
        file.set_submenu(Some(&submenu));
        bar.append(&file);
        let fired = Rc::new(Cell::new(0));
        let item = gtk::MenuItem::with_label("Switch Repository");
        let calls = fired.clone();
        item.connect_activate(move |_| calls.set(calls.get() + 1));
        item.add_accelerator(
            "activate",
            &group,
            *gtk::gdk::keys::constants::o,
            gtk::gdk::ModifierType::CONTROL_MASK,
            gtk::AccelFlags::VISIBLE,
        );
        submenu.append(&item);
        container.show_all();
        bar.hide();
        let activate = || {
            activate_shortcut(
                &window,
                *gtk::gdk::keys::constants::o,
                gtk::gdk::ModifierType::CONTROL_MASK,
            )
        };
        assert!(!activate(), "reproduce GTK rejecting a hidden ancestor");
        prepare_hidden_menu(&bar);
        assert!(activate(), "Ctrl+O must activate the hidden menu item");
        assert_eq!(fired.get(), 1);
        let later = gtk::MenuItem::with_label("Quit Completely");
        let calls = fired.clone();
        later.connect_activate(move |_| calls.set(calls.get() + 10));
        let quit = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::MOD1_MASK;
        later.add_accelerator(
            "activate",
            &group,
            *gdk::keys::constants::q,
            quit,
            gtk::AccelFlags::VISIBLE,
        );
        submenu.append(&later);
        later.show();
        assert!(
            activate_shortcut(&window, *gdk::keys::constants::q, quit),
            "an item added after the window opened keeps its shortcut"
        );
        assert_eq!(fired.replace(1), 11);
        let copy = gtk::MenuItem::with_label("Copy");
        copy.add_accelerator(
            "activate",
            &group,
            *gtk::gdk::keys::constants::c,
            gtk::gdk::ModifierType::CONTROL_MASK,
            gtk::AccelFlags::VISIBLE,
        );
        submenu.append(&copy);
        assert!(
            !activate_shortcut(
                &window,
                *gtk::gdk::keys::constants::c,
                gtk::gdk::ModifierType::CONTROL_MASK
            ),
            "editor copy must not be intercepted"
        );
        item.set_sensitive(false);
        assert!(!activate(), "disabled actions must stay disabled");
        assert_eq!(fired.get(), 1);
        container.show_all();
        assert!(
            !bar.is_visible(),
            "bringing a window forward must not reveal its menu bar"
        );
        window.close();
    }
}
