app = defines.get("app", "bin/Loom.app")
icon_path = defines.get("icon", "bin/Loom.app/Contents/Resources/Loom.icns")
background_path = defines.get("background", "packaging/macos/dmg-background.tiff")

format = "UDZO"
files = [app]
symlinks = {"Applications": "/Applications"}
icon = icon_path
background = background_path

window_rect = ((200, 120), (660, 400))
default_view = "icon-view"
show_status_bar = False
show_tab_view = False
show_toolbar = False
show_pathbar = False
show_sidebar = False
sidebar_width = 180

arrange_by = None
grid_offset = (0, 0)
grid_spacing = 100
scroll_position = (0, 0)
label_pos = "bottom"
text_size = 13
icon_size = 96

icon_locations = {
    "Loom.app": (185, 190),
    "Applications": (475, 190),
}
