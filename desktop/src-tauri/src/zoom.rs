//! The display size every window shares: View > Zoom In, Zoom Out, Actual Size.
use crate::{commands::Desktop, state::Preferences};
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager, Webview};

const LEVELS: [u16; 11] = [50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200];

/// A percentage, always one of `LEVELS`.
#[derive(Clone, Copy, Debug, PartialEq, Deserialize, Serialize)]
#[serde(try_from = "u16", into = "u16")]
pub struct Zoom(u16);

impl Default for Zoom {
    fn default() -> Self {
        Self(100)
    }
}

impl TryFrom<u16> for Zoom {
    type Error = String;

    fn try_from(percent: u16) -> Result<Self, String> {
        match LEVELS.contains(&percent) {
            true => Ok(Self(percent)),
            false => Err(format!("{percent}% is not a zoom level.")),
        }
    }
}

impl From<Zoom> for u16 {
    fn from(zoom: Zoom) -> Self {
        zoom.0
    }
}

#[derive(Clone, Copy, Debug)]
pub enum Step {
    In,
    Out,
    Reset,
}

impl Zoom {
    fn step(self, step: Step) -> Self {
        let next = match step {
            Step::In => LEVELS.into_iter().find(|level| *level > self.0),
            Step::Out => LEVELS.into_iter().rev().find(|level| *level < self.0),
            Step::Reset => return Self::default(),
        };
        next.map_or(self, Self)
    }

    fn factor(self) -> f64 {
        f64::from(self.0) / 100.0
    }
}

/// How many window units one CSS pixel of a webview covers. Coordinates the
/// shell sends are CSS pixels, so native placement multiplies them by this.
pub fn factor(app: &AppHandle) -> f64 {
    Preferences::load(&app.state::<Desktop>().directory)
        .zoom
        .factor()
}

/// Saves the next display size and applies it to every window. The shell sees
/// its viewport change size and reports its layout again.
pub fn change(app: &AppHandle, step: Step) -> Result<(), String> {
    let desktop = app.state::<Desktop>();
    // As with the theme (appearance::update): the lock covers only the file,
    // and the queued apply reads what is saved by then.
    {
        let _saving = desktop.preferences.lock().unwrap();
        let mut saved = Preferences::load(&desktop.directory);
        saved.zoom = saved.zoom.step(step);
        saved.save(&desktop.directory)?;
    }
    let handle = app.clone();
    app.run_on_main_thread(move || {
        let factor = factor(&handle);
        for view in handle.webviews().values() {
            let _ = apply(view, factor);
        }
    })
    .map_err(|error| error.to_string())
}

/// Shows `view` at the display size. New webviews start at 100%.
pub fn apply(view: &Webview, factor: f64) -> tauri::Result<()> {
    #[cfg(target_os = "macos")]
    if view.label().starts_with("shell-") {
        view.eval(shell_style(factor))?;
    }
    view.set_zoom(factor)
}

/// The traffic lights keep their size, so the shell's room for them must not
/// scale with its page.
#[cfg(target_os = "macos")]
pub fn shell_style(factor: f64) -> String {
    format!("document.documentElement.style.setProperty('--zoom', '{factor}');")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn steps_walk_the_levels_and_stop_at_the_ends() {
        let mut zoom = Zoom::default();
        for expected in [110, 125, 150, 175, 200, 200] {
            zoom = zoom.step(Step::In);
            assert_eq!(zoom, Zoom(expected));
        }
        assert_eq!(zoom.step(Step::Reset), Zoom(100));
        assert_eq!(zoom.factor(), 2.0);
        zoom = Zoom::default();
        for expected in [90, 80, 75, 67, 50, 50] {
            zoom = zoom.step(Step::Out);
            assert_eq!(zoom, Zoom(expected));
        }
    }
}
