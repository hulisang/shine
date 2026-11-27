package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

func (m *Model) pageProfiles(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("%d saved profiles · Work dir: %s", len(m.App.Cfg.Profiles), m.App.Store.DataDir())

	pageHeader(c, "Profiles", subtitle, func() {
		if ui.Button(c, "Import File").Icon(IconUpload).Outline().Small().Clicked() {
			// Native file dialogs pump messages; finish the click pass first.
			c.After(m.openImportYAMLDialog)
		}
		if ui.Button(c, "New Blank").Icon(IconPlus).Outline().Small().Clicked() {
			meta, err := m.App.CreateLocalProfile(fmt.Sprintf("Profile %d", len(m.App.Cfg.Profiles)+1))
			if err != nil {
				m.Toaster.Show("Create Failed", err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show("Profile Created", meta.Name, ui.ToastSuccess)
			}
		}
		if ui.Button(c, "Reload Core").Icon(IconRefresh).Small().Clicked() {
			m.App.ReloadActiveProfileAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(14).Children(func() {
		// Sparkle-style quick URL subscription import bar
		ui.Row(c).FillWidth().Pad(12).Gap(8).Radius(12).Items(ui.Center).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				urlField := ui.TextField(c, &m.SubURL, "Subscription URL", "https://example.com/subscribe?token=...").Grow(2)
				ui.TextField(c, &m.SubName, "Profile Name", "Optional name").Grow(1)
				busy := m.App.IsProfileBusy("__import__")
				if busy {
					ui.Spinner(c)
				}
				importClicked := ui.Button(c, "Import").Icon(IconPlus).Disabled(busy || strings.TrimSpace(m.SubURL) == "").Clicked()
				if importClicked || (urlField.Submitted() && strings.TrimSpace(m.SubURL) != "") {
					u := strings.TrimSpace(m.SubURL)
					n := strings.TrimSpace(m.SubName)
					m.SubURL = ""
					m.SubName = ""
					m.App.DownloadProfileAsync(u, n, "")
				}
			})

		ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().FillWidth()

		if len(m.App.Cfg.Profiles) == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(10).Pad(32).Children(func() {
				ui.Row(c).Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
					ui.Icon(c, IconProfiles).Size(26, 26).Color(theme.Primary)
				})
				ui.Text(c, "No Profiles Yet").FontSize(16).Bold()
				ui.Paragraph(c, "Paste a Mihomo/Clash subscription URL above, drop a local .yaml file into the window, or click New Blank.", 3).
					Muted().TextCenter().MaxWidth(440)
			})
			return
		}

		ui.Scroll(c).Grow(1).FillWidth().Gap(10).Scrollbars().Children(func() {
			ui.Grid(c, 290).FillWidth().Gap(10).Children(func() {
				for _, p := range m.App.Cfg.Profiles {
					m.profileCard(c, p)
				}
			})
		})
	})
}

func (m *Model) openImportYAMLDialog() {
	if m.fileDialogOpen {
		return
	}
	m.fileDialogOpen = true
	err := app.OpenFilesAsync(app.OpenFileOptions{
		Title:         "Import Local Mihomo YAML Profile",
		AllowMultiple: true,
		Filters: []app.FileFilter{
			{Name: "YAML Profiles", Pattern: "*.yaml;*.yml"},
		},
	}, func(files []app.FileRef, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast("Import Failed", err.Error(), ui.ToastError)
			return
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			file := f
			_ = file.ReadAll(func(data []byte, readErr error) {
				if readErr != nil {
					m.App.PushToast("Import Failed", readErr.Error(), ui.ToastError)
					return
				}
				name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
				m.App.Inv.Post(func() {
					meta, importErr := m.App.ImportLocalProfile(name, data)
					if importErr != nil {
						m.Toaster.Show("Import Failed", importErr.Error(), ui.ToastError)
						return
					}
					m.Toaster.Show("Profile Imported", meta.Name, ui.ToastSuccess)
				})
			})
		}
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show("Import Unavailable", err.Error(), ui.ToastWarning)
	}
}

func (m *Model) exportProfileYAML(p config.ProfileMeta) {
	if m.fileDialogOpen {
		return
	}
	raw, err := m.App.Store.ReadProfileYAML(p.ID)
	if err != nil {
		m.Toaster.Show("Export Failed", err.Error(), ui.ToastError)
		return
	}
	suggested := sanitizeFilename(p.Name) + ".yaml"
	m.fileDialogOpen = true
	err = app.SaveFileAsync(app.SaveFileOptions{
		Title:            "Export Profile YAML",
		SuggestedName:    suggested,
		DefaultExtension: "yaml",
		Filters: []app.FileFilter{
			{Name: "YAML Profile", Pattern: "*.yaml;*.yml"},
		},
	}, func(sink *app.FileSink, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast("Export Failed", err.Error(), ui.ToastError)
			return
		}
		if sink == nil {
			return
		}
		_ = sink.Write([]byte(raw), func(writeErr error) {
			if writeErr != nil {
				m.App.PushToast("Export Failed", writeErr.Error(), ui.ToastError)
				_ = sink.Close(nil)
				return
			}
			_ = sink.Close(func(closeErr error) {
				if closeErr != nil {
					m.App.PushToast("Export Failed", closeErr.Error(), ui.ToastError)
					return
				}
				m.App.PushToast("Profile Exported", sink.Name(), ui.ToastSuccess)
			})
		})
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show("Export Unavailable", err.Error(), ui.ToastWarning)
	}
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "profile"
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", `"`, "-", "<", "-", ">", "-", "|", "-")
	return replacer.Replace(name)
}

func (m *Model) profileApplyStatus() string {
	applied := m.App.ProfileApply
	status := "No managed profile applied"
	if applied.Applied {
		status = "Applied: " + applied.Name
		if applied.ID != "" && applied.ID == m.App.Cfg.ActiveProfile {
			for _, p := range m.App.Cfg.Profiles {
				if p.ID == applied.ID && !p.UpdatedAt.Equal(applied.UpdatedAt) {
					status += " (previous revision)"
					break
				}
			}
		}
	} else if m.App.CoreStatus.State == mihomo.StateExternal {
		status += " · External core"
	} else if m.App.CoreStatus.State != mihomo.StateRunning {
		status += " · Core offline"
	}
	if applied.Uncertain {
		status += " · Apply state uncertain"
	}
	if applied.Pending {
		status += " · Applying selected profile"
	}
	if applied.LastError != "" {
		status += " · Apply failed"
	}
	return status
}

func (m *Model) profileCard(c ui.C, p config.ProfileMeta) {
	theme := c.Theme()
	active := m.App.Cfg.ActiveProfile == p.ID
	busy := m.App.IsProfileBusy(p.ID)
	bg := theme.Card
	borderCol := theme.Border
	if active {
		bg = theme.Primary.Mix(theme.Card, 0.88)
		borderCol = theme.Primary
	}
	frac, usageText := formatUsageFraction(p)

	card := ui.Column(c.Key("prof-"+p.ID)).Pad(14).Gap(10).Radius(12).
		Background(bg).Border(1, borderCol).
		Hit(ui.ID(c.Key("prof-hit-"+p.ID)), "Profile "+p.Name).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, p.Name).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if active {
					ui.Text(c, "Selected").FontSize(10).Bold().Color(theme.PrimaryForeground).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary)
				} else {
					ui.Text(c, p.Type).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
			})

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, usageText).FontSize(11).Muted()
					ui.Spacer(c)
					ui.Text(c, state.FormatExpire(p.Expire)).FontSize(11).Muted()
				})
				if p.Total > 0 {
					ui.Progress(c, frac).FillWidth().Height(6)
				}
				metaLine := "Updated " + state.FormatRelativeTime(p.UpdatedAt)
				if p.Type == "remote" && p.UpdateMinutes > 0 {
					metaLine += " · Auto " + formatUpdateInterval(p.UpdateMinutes)
				}
				ui.Text(c, metaLine).FontSize(11).Muted().Ellipsis()
			})

			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				// Keep the profile name in the button's accessible label, not its visible caption.
				compact := func(button ui.Box, caption string) ui.Box {
					return button.XSmall().Children(func() {
						ui.Text(c, caption).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				}
				if !active {
					if compact(ui.Button(c, "Activate "+p.Name), "Activate").Clicked() {
						id := p.ID
						c.After(func() { m.App.ActivateProfile(id) })
					}
				}
				if p.Type == "remote" && p.URL != "" {
					if compact(ui.Button(c, "Update "+p.Name).Outline(), "Update").
						Disabled(busy).
						Clicked() {
						urlStr, name, id := p.URL, p.Name, p.ID
						c.After(func() { m.App.DownloadProfileAsync(urlStr, name, id) })
					}
				}
				if compact(ui.Button(c, "Edit "+p.Name).Outline(), "Edit").Clicked() {
					id, name := p.ID, p.Name
					c.After(func() {
						raw, err := m.App.Store.ReadProfileYAML(id)
						if err != nil {
							m.Toaster.Show("Read Failed", err.Error(), ui.ToastError)
							return
						}
						m.openProfileEditor(id, name, raw)
					})
				}
				ui.Spacer(c)
				if ui.Button(c, "Delete "+p.Name).DestructiveOutline().XSmall().Icon(IconTrash).IconOnly().Clicked() {
					id, name := p.ID, p.Name
					c.After(func() {
						if err := m.App.DeleteProfile(id); err != nil {
							m.Toaster.Show("Delete Failed", err.Error(), ui.ToastError)
							return
						}
						m.Toaster.Show("Profile Deleted", name, ui.ToastInfo)
					})
				}
			})
		})

	prof := p
	ui.ContextMenu(c, card, func(items *ui.MenuItems) {
		if !active {
			if items.Item("Activate").Clicked() {
				c.After(func() { m.App.ActivateProfile(prof.ID) })
			}
		}
		if prof.Type == "remote" && prof.URL != "" {
			if items.Item("Update Now").Clicked() {
				c.After(func() { m.App.DownloadProfileAsync(prof.URL, prof.Name, prof.ID) })
			}
			if items.Item("Copy Subscription URL").Clicked() {
				c.After(func() {
					if err := app.SetClipboardText(prof.URL); err != nil {
						m.Toaster.Show("Copy Failed", err.Error(), ui.ToastError)
					} else {
						m.Toaster.Show("Copied", "Subscription URL copied to clipboard", ui.ToastSuccess)
					}
				})
			}
			if prof.HomeURL != "" {
				if items.Item("Open Home Page").Clicked() {
					c.After(func() {
						if err := app.OpenURL(prof.HomeURL); err != nil {
							m.Toaster.Show("Open URL Failed", err.Error(), ui.ToastError)
						}
					})
				}
			}
			if items.Item("Auto-Update Schedule...").Clicked() {
				c.After(func() {
					m.ScheduleProfileID = prof.ID
					m.ScheduleName = prof.Name
					m.ScheduleMinutesStr = strconv.Itoa(prof.UpdateMinutes)
					m.ScheduleModalOpen = true
				})
			}
			items.Separator()
		}
		if items.Item("Edit YAML").Clicked() {
			c.After(func() {
				raw, err := m.App.Store.ReadProfileYAML(prof.ID)
				if err != nil {
					m.Toaster.Show("Read Failed", err.Error(), ui.ToastError)
					return
				}
				m.openProfileEditor(prof.ID, prof.Name, raw)
			})
		}
		if items.Item("Export / Save As...").Clicked() {
			c.After(func() { m.exportProfileYAML(prof) })
		}
		items.Separator()
		if items.Item("Delete").Clicked() {
			c.After(func() {
				if err := m.App.DeleteProfile(prof.ID); err != nil {
					m.Toaster.Show("Delete Failed", err.Error(), ui.ToastError)
					return
				}
				m.Toaster.Show("Profile Deleted", prof.Name, ui.ToastInfo)
			})
		}
	})
}

func formatUpdateInterval(minutes int) string {
	if minutes <= 0 {
		return "Off"
	}
	if minutes%1440 == 0 {
		return fmt.Sprintf("%dd", minutes/1440)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%dh", minutes/60)
	}
	return fmt.Sprintf("%dm", minutes)
}

func (m *Model) profileEditModal(c ui.C) {
	if !m.EditModalOpen {
		return
	}
	m.syncProfileEditorSnapshots()
	ui.ModalWith(c, &m.EditModalOpen, "Edit Profile YAML", ui.ModalSpec{
		Description: "Line numbers, YAML syntax highlighting, and Find & Replace (Ctrl+F / Ctrl+H). Validated before saving.",
		Width:       780,
	}, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if m.EditProfileName != "" {
					ui.Text(c, m.EditProfileName).FontSize(13).Bold().Ellipsis().Grow(1)
				} else {
					ui.Spacer(c)
				}
				lines := strings.Count(m.EditYAML, "\n") + 1
				ui.Text(c, fmt.Sprintf("%d lines", lines)).FontSize(11).Muted().Mono()
				if ui.Button(c, "Find").Icon(IconSearch).Outline().XSmall().Clicked() {
					m.openFindBar(false)
				}
				if ui.Button(c, "Replace").Outline().XSmall().Clicked() {
					m.openFindBar(true)
				}
			})
			if m.EditFindOpen {
				codeeditor.FindBarView(c, "Find and Replace", &m.EditFind).FillWidth()
			}
			codeeditor.View(c, "Profile YAML", &m.EditCode).FillWidth().Height(400)
		})
	}, func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(c, 1)
			if ui.Button(c, "Cancel").Outline().Clicked() {
				m.EditModalOpen = false
			}
			if ui.Button(c, "Save YAML").Clicked() {
				content := m.EditYAML
				if m.EditDoc != nil {
					content = m.EditDoc.String()
					m.EditYAML = content
				}
				if err := m.App.SaveProfileYAML(m.EditProfileID, content); err != nil {
					c.After(func() { m.Toaster.Show("Save Failed", err.Error(), ui.ToastError) })
					return
				}
				m.EditModalOpen = false
				m.Toaster.Show("Saved", m.EditProfileName, ui.ToastSuccess)
			}
		})
	})
}

func (m *Model) profileScheduleModal(c ui.C) {
	if !m.ScheduleModalOpen {
		return
	}
	ui.ModalWith(c, &m.ScheduleModalOpen, "Profile Auto-Update Schedule", ui.ModalSpec{
		Description: "Set interval in minutes (0 disables automatic background updates).",
		Width:       460,
	}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "Profile Name").FontSize(13).Width(110)
				ui.TextField(c, &m.ScheduleName, "Profile Name", "My Subscription").Grow(1)
			})
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "Interval (min)").FontSize(13).Width(110)
				ui.TextField(c, &m.ScheduleMinutesStr, "Update interval in minutes", "0").Width(120)
				ui.Spacer(c)
			})
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				for _, preset := range []struct {
					label string
					mins  string
				}{
					{"Off", "0"},
					{"1h", "60"},
					{"6h", "360"},
					{"12h", "720"},
					{"24h", "1440"},
				} {
					if ui.Button(c, preset.label).Outline().XSmall().Clicked() {
						m.ScheduleMinutesStr = preset.mins
					}
				}
			})
		})
	}, func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(c, 1)
			if ui.Button(c, "Cancel").Outline().Clicked() {
				m.ScheduleModalOpen = false
			}
			if ui.Button(c, "Save Schedule").Clicked() {
				mins, err := strconv.Atoi(strings.TrimSpace(m.ScheduleMinutesStr))
				if err != nil || mins < 0 {
					c.After(func() { m.Toaster.Show("Invalid Interval", "Enter a non-negative number of minutes.", ui.ToastError) })
					return
				}
				if err := m.App.UpdateProfileSchedule(m.ScheduleProfileID, m.ScheduleName, mins); err != nil {
					c.After(func() { m.Toaster.Show("Update Schedule Failed", err.Error(), ui.ToastError) })
					return
				}
				m.ScheduleModalOpen = false
				m.Toaster.Show("Schedule Saved", formatUpdateInterval(mins), ui.ToastSuccess)
			}
		})
	})
}
