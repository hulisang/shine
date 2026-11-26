package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

func (m *Model) pageProfiles(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("%d saved profiles · Work dir: %s", len(m.App.Cfg.Profiles), m.App.Store.DataDir())

	pageHeader(c, "Profiles", subtitle, func() {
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
				busy := m.App.BusyProfileID == "__import__"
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
				ui.Paragraph(c, "Paste a Mihomo/Clash subscription URL above or click New Blank to create a local YAML profile.", 3).
					Muted().TextCenter().MaxWidth(420)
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
	bg := theme.Card
	borderCol := theme.Border
	if active {
		bg = theme.Primary.Mix(theme.Card, 0.88)
		borderCol = theme.Primary
	}
	frac, usageText := formatUsageFraction(p)

	ui.Column(c.Key("prof-"+p.ID)).Pad(14).Gap(10).Radius(12).
		Background(bg).Border(1, borderCol).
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
				ui.Text(c, "Updated "+state.FormatRelativeTime(p.UpdatedAt)).FontSize(11).Muted()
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
						Disabled(m.App.BusyProfileID == p.ID).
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
						m.EditProfileID = id
						m.EditProfileName = name
						m.EditYAML = raw
						m.EditModalOpen = true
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
}

func (m *Model) profileEditModal(c ui.C) {
	if !m.EditModalOpen {
		return
	}
	ui.ModalWith(c, &m.EditModalOpen, "Edit Profile YAML", ui.ModalSpec{
		Description: "Changes are validated as YAML before saving.",
		Width:       640,
	}, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			if m.EditProfileName != "" {
				ui.Text(c, m.EditProfileName).FillWidth().FontSize(13).Bold().Ellipsis()
			}
			ui.TextArea(c, &m.EditYAML, "Profile YAML", "").FillWidth().Height(320).Mono()
		})
	}, func() {
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, "Cancel").Outline().Clicked() {
				m.EditModalOpen = false
			}
			if ui.Button(c, "Save YAML").Clicked() {
				if err := m.App.SaveProfileYAML(m.EditProfileID, m.EditYAML); err != nil {
					m.Toaster.Show("Save Failed", err.Error(), ui.ToastError)
					return
				}
				m.EditModalOpen = false
				m.Toaster.Show("Saved", m.EditProfileName, ui.ToastSuccess)
			}
		})
	})
}
