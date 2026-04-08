package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/jad21/pj/internal/disk"
	pmodel "github.com/jad21/pj/internal/model"
	"github.com/jad21/pj/internal/store"
)

const (
	nameWidth    = 18
	branchWidth  = 14
	commitWidth  = 8
	updatedWidth = 16
	sizeWidth    = 9
)

type sortColumn int

const (
	sortByName sortColumn = iota
	sortByBranch
	sortByCommit
	sortByLastUpdated
	sortBySize
	sortByPath
)

type CleanFunc func(project pmodel.Project) (pmodel.Project, string, error)

type RefreshEvent struct {
	Project   pmodel.Project
	Completed int
	Total     int
	Done      bool
	Error     string
}

type RefreshFunc func(projects []pmodel.Project) <-chan RefreshEvent

var (
	titleStyle       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("230")).Background(lipgloss.Color("31")).Padding(0, 1)
	helpStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("109"))
	buttonStyle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Background(lipgloss.Color("28")).Padding(0, 1)
	headerStyle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("222"))
	rowStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	activeRowStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("230")).Background(lipgloss.Color("36"))
	emptyStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	filterLabelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	statusStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("121"))
	warnStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("229")).Background(lipgloss.Color("166")).Padding(0, 1)
)

type model struct {
	projects         []pmodel.Project
	filtered         []pmodel.Project
	filter           string
	cursor           int
	selected         string
	width            int
	height           int
	quitting         bool
	status           string
	confirmingClean  bool
	confirmingDelete bool
	renaming         bool
	renameInput      string
	selectingOpener  bool
	openerOptions    []string
	openerCursor     int
	sortBy           sortColumn
	sortDesc         bool
	cleanFn          CleanFunc
	refreshStream    <-chan RefreshEvent
	refreshing       bool
	refreshDone      int
	refreshTotal     int
	refreshError     string
}

type colRange struct {
	col   sortColumn
	start int
	width int
}

func Run(projects []pmodel.Project, cleanFn CleanFunc, refreshFn RefreshFunc) (string, error) {
	return RunWithFilter(projects, cleanFn, refreshFn, "")
}

func RunWithFilter(projects []pmodel.Project, cleanFn CleanFunc, refreshFn RefreshFunc, initialFilter string) (string, error) {
	base := append([]pmodel.Project(nil), projects...)
	m := model{
		projects: base,
		filter:   strings.TrimSpace(initialFilter),
		sortBy:   sortByLastUpdated,
		sortDesc: true,
		cleanFn:  cleanFn,
	}
	if refreshFn != nil {
		m.refreshStream = refreshFn(base)
		m.refreshing = m.refreshStream != nil
		m.refreshTotal = len(base)
	}
	m.applyFilter()

	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	result, err := p.Run()
	if err != nil {
		return "", err
	}

	finalModel, ok := result.(model)
	if !ok {
		return "", nil
	}

	return finalModel.selected, nil
}

func (m model) Init() tea.Cmd {
	if m.refreshing {
		return waitRefreshEvent(m.refreshStream)
	}

	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case RefreshEvent:
		m.applyRefresh(msg)
		if m.refreshing {
			return m, waitRefreshEvent(m.refreshStream)
		}
		return m, nil
	case refreshClosedMsg:
		m.refreshing = false
		return m, nil
	case tea.MouseMsg:
		m.handleMouse(msg)
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

type refreshClosedMsg struct{}

func waitRefreshEvent(stream <-chan RefreshEvent) tea.Cmd {
	return func() tea.Msg {
		if stream == nil {
			return refreshClosedMsg{}
		}

		event, ok := <-stream
		if !ok {
			return refreshClosedMsg{}
		}

		return event
	}
}

func (m *model) applyRefresh(event RefreshEvent) {
	if event.Total > 0 {
		m.refreshTotal = event.Total
	}
	m.refreshDone = event.Completed

	selectedPath := ""
	if len(m.filtered) > 0 && m.cursor >= 0 && m.cursor < len(m.filtered) {
		selectedPath = m.filtered[m.cursor].Path
	}

	if event.Project.Path != "" {
		m.replaceProject(event.Project)
		m.applyFilter()
		if selectedPath != "" {
			m.moveCursorToPath(selectedPath)
		}
	}

	if event.Error != "" {
		m.refreshError = event.Error
	}

	if event.Done {
		m.refreshing = false
		return
	}

	m.refreshing = true
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.selectingOpener {
		return m.handleOpenerKey(msg)
	}

	if m.renaming {
		return m.handleRenameKey(msg)
	}

	if m.confirmingClean || m.confirmingDelete {
		if msg.Type == tea.KeyEsc {
			m.confirmingClean = false
			m.confirmingDelete = false
			m.status = "Accion cancelada."
			return m, nil
		}

		if msg.Type == tea.KeyEnter {
			if m.confirmingClean {
				m.executeClean()
			} else {
				m.executeDelete()
			}
			return m, nil
		}

		if msg.Type == tea.KeyRunes {
			r := strings.ToLower(msg.String())
			switch r {
			case "y", "s":
				if m.confirmingClean {
					m.executeClean()
				} else {
					m.executeDelete()
				}
			case "n":
				m.confirmingClean = false
				m.confirmingDelete = false
				m.status = "Accion cancelada."
			}
			return m, nil
		}
	}

	switch msg.Type {
	case tea.KeyCtrlC:
		m.quitting = true
		return m, tea.Quit
	case tea.KeyCtrlR:
		m.sortDesc = !m.sortDesc
		m.applyFilter()
		return m, nil
	case tea.KeyCtrlL:
		m.startCleanConfirm()
		return m, nil
	case tea.KeyCtrlD:
		m.startDeleteConfirm()
		return m, nil
	case tea.KeyCtrlN:
		m.startRename()
		return m, nil
	case tea.KeyCtrlO:
		m.startOpenerSelect()
		return m, nil
	case tea.KeyF1:
		m.setSortColumn(sortByName)
		return m, nil
	case tea.KeyF2:
		m.setSortColumn(sortByBranch)
		return m, nil
	case tea.KeyF3:
		m.setSortColumn(sortByCommit)
		return m, nil
	case tea.KeyF4:
		m.setSortColumn(sortByLastUpdated)
		return m, nil
	case tea.KeyF5:
		m.setSortColumn(sortBySize)
		return m, nil
	case tea.KeyF6:
		m.setSortColumn(sortByPath)
		return m, nil
	case tea.KeyRunes:
		m.filter += msg.String()
		m.applyFilter()
		return m, nil
	case tea.KeyBackspace, tea.KeyDelete:
		if m.filter != "" {
			m.filter = trimLastRune(m.filter)
			m.applyFilter()
		}
		return m, nil
	case tea.KeyEsc:
		if m.filter != "" {
			m.filter = ""
			m.applyFilter()
			return m, nil
		}
		m.quitting = true
		return m, tea.Quit
	case tea.KeyUp:
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil
	case tea.KeyDown:
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
		}
		return m, nil
	case tea.KeyEnter:
		if len(m.filtered) > 0 {
			m.selected = m.filtered[m.cursor].Path
		}
		m.quitting = true
		return m, tea.Quit
	}

	return m, nil
}

func (m *model) handleMouse(msg tea.MouseMsg) {
	if msg.Button == tea.MouseButtonWheelUp {
		if m.cursor > 0 {
			m.cursor--
		}
		return
	}

	if msg.Button == tea.MouseButtonWheelDown {
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
		}
		return
	}

	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return
	}

	if m.handleCleanButtonClick(msg.Y) {
		return
	}

	if m.handleHeaderClick(msg.X, msg.Y) {
		return
	}

	m.handleRowClick(msg.Y)
}

func (m *model) handleCleanButtonClick(y int) bool {
	if y != m.buttonY() {
		return false
	}

	m.startCleanConfirm()
	return true
}

func (m *model) handleHeaderClick(x, y int) bool {
	if y != m.headerY() {
		return false
	}

	pathWidth := m.pathWidth()
	for _, rg := range columnRanges(pathWidth) {
		if x >= rg.start && x < rg.start+rg.width {
			m.setSortColumn(rg.col)
			return true
		}
	}

	return false
}

func (m *model) handleRowClick(y int) {
	if len(m.filtered) == 0 {
		return
	}

	firstRow := m.firstRowY()
	start, end := m.visibleRange()
	if y < firstRow || y >= firstRow+(end-start) {
		return
	}

	idx := start + (y - firstRow)
	if idx >= 0 && idx < len(m.filtered) {
		m.cursor = idx
	}
}

func (m *model) startCleanConfirm() {
	if len(m.filtered) == 0 {
		m.status = "No hay proyecto seleccionado para limpiar."
		return
	}

	target := m.filtered[m.cursor]
	m.confirmingDelete = false
	m.renaming = false
	m.selectingOpener = false
	m.confirmingClean = true
	m.status = fmt.Sprintf("Confirmar limpieza de %s (%s)? y/n", target.Name, strings.Join(disk.DefaultCleanTargets, ", "))
}

func (m *model) startDeleteConfirm() {
	if len(m.filtered) == 0 {
		m.status = "No hay proyecto seleccionado para eliminar."
		return
	}

	target := m.filtered[m.cursor]
	m.confirmingClean = false
	m.renaming = false
	m.selectingOpener = false
	m.confirmingDelete = true
	m.status = fmt.Sprintf("Confirmar eliminacion de %s? y/n", target.Name)
}

func (m *model) startRename() {
	if len(m.filtered) == 0 {
		m.status = "No hay proyecto seleccionado para renombrar."
		return
	}

	target := m.filtered[m.cursor]
	m.confirmingClean = false
	m.confirmingDelete = false
	m.selectingOpener = false
	m.renaming = true
	m.renameInput = target.Name
	m.status = fmt.Sprintf("Renombrar %s: escribe nuevo nombre y Enter", target.Name)
}

func (m *model) startOpenerSelect() {
	if len(m.filtered) == 0 {
		m.status = "No hay proyecto seleccionado para abrir."
		return
	}

	openers := detectedOpeners()
	if len(openers) == 0 {
		m.status = "No hay openers disponibles."
		return
	}

	preferred := loadPreferredOpener()
	preferred = normalizeOpenerAlias(preferred)
	cursor := 0
	for i, opener := range openers {
		if opener == preferred {
			cursor = i
			break
		}
	}

	m.confirmingClean = false
	m.confirmingDelete = false
	m.renaming = false
	m.selectingOpener = true
	m.openerOptions = openers
	m.openerCursor = cursor
	m.status = "Seleccionar opener: Enter abre | Esc cancela"
}

func (m *model) executeClean() {
	m.confirmingClean = false
	if len(m.filtered) == 0 {
		m.status = "No hay proyecto seleccionado para limpiar."
		return
	}

	if m.cleanFn == nil {
		m.status = "Limpieza no disponible."
		return
	}

	target := m.filtered[m.cursor]
	updated, message, err := m.cleanFn(target)

	m.replaceProject(updated)
	m.applyFilter()
	m.moveCursorToPath(updated.Path)

	if err != nil {
		if message == "" {
			message = "Limpieza incompleta"
		}
		m.status = fmt.Sprintf("%s: %v", message, err)
		return
	}

	if message == "" {
		message = "Limpieza completada."
	}
	m.status = message
}

func (m *model) executeDelete() {
	m.confirmingDelete = false
	if len(m.filtered) == 0 {
		m.status = "No hay proyecto seleccionado para eliminar."
		return
	}

	target := m.filtered[m.cursor]
	if err := deleteProjectByPath(target.Path); err != nil {
		m.status = fmt.Sprintf("Eliminacion fallida: %v", err)
		return
	}

	m.removeProjectByPath(target.Path)
	m.applyFilter()
	m.status = fmt.Sprintf("Proyecto eliminado: %s", target.Name)
}

func (m model) handleRenameKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.renaming = false
		m.renameInput = ""
		m.status = "Renombrado cancelado."
		return m, nil
	case tea.KeyEnter:
		m.applyRename()
		return m, nil
	case tea.KeyBackspace, tea.KeyDelete:
		if m.renameInput != "" {
			m.renameInput = trimLastRune(m.renameInput)
		}
		m.status = "Nuevo nombre: " + m.renameInput
		return m, nil
	case tea.KeyRunes:
		m.renameInput += msg.String()
		m.status = "Nuevo nombre: " + m.renameInput
		return m, nil
	default:
		return m, nil
	}
}

func (m *model) applyRename() {
	if len(m.filtered) == 0 {
		m.renaming = false
		m.status = "No hay proyecto seleccionado para renombrar."
		return
	}

	target := m.filtered[m.cursor]
	newName := strings.TrimSpace(m.renameInput)
	if newName == "" {
		m.status = "Nombre invalido."
		return
	}

	if newName == target.Name {
		m.renaming = false
		m.renameInput = ""
		m.status = "Sin cambios de nombre."
		return
	}

	if err := renameProject(target.Name, newName); err != nil {
		m.status = fmt.Sprintf("Renombrado fallido: %v", err)
		return
	}

	target.Name = newName
	m.replaceProject(target)
	m.applyFilter()
	m.moveCursorToPath(target.Path)
	m.renaming = false
	m.renameInput = ""
	m.status = fmt.Sprintf("Proyecto renombrado: %s", newName)
}

func (m model) handleOpenerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.selectingOpener = false
		m.status = "Apertura cancelada."
		return m, nil
	case tea.KeyUp:
		if m.openerCursor > 0 {
			m.openerCursor--
		}
		return m, nil
	case tea.KeyDown:
		if m.openerCursor < len(m.openerOptions)-1 {
			m.openerCursor++
		}
		return m, nil
	case tea.KeyEnter:
		if len(m.filtered) == 0 || len(m.openerOptions) == 0 {
			m.selectingOpener = false
			return m, nil
		}

		target := m.filtered[m.cursor]
		opener := m.openerOptions[m.openerCursor]
		if err := openProjectWith(target.Path, opener); err != nil {
			m.status = fmt.Sprintf("No se pudo abrir: %v", err)
		} else {
			m.status = fmt.Sprintf("Abriendo %s con %s", target.Name, openerDisplayName(opener))
		}
		m.selectingOpener = false
		_ = savePreferredOpener(opener)
		return m, nil
	default:
		return m, nil
	}
}

func (m *model) replaceProject(updated pmodel.Project) {
	for i := range m.projects {
		if m.projects[i].Path == updated.Path {
			m.projects[i] = updated
			return
		}
	}

	m.projects = append(m.projects, updated)
}

func (m *model) removeProjectByPath(path string) {
	keep := m.projects[:0]
	for _, project := range m.projects {
		if project.Path != path {
			keep = append(keep, project)
		}
	}
	m.projects = keep
}

func (m *model) moveCursorToPath(path string) {
	for i := range m.filtered {
		if m.filtered[i].Path == path {
			m.cursor = i
			return
		}
	}
}

func (m model) View() string {
	if m.quitting {
		return ""
	}

	var b strings.Builder
	b.WriteString(titleStyle.Render(" PJ - Navegador de Proyectos "))
	b.WriteString("\n")
	b.WriteString(filterLabelStyle.Render("Filtro:"))
	if m.filter == "" {
		b.WriteString(" ")
		b.WriteString(helpStyle.Render("(escribe para buscar)"))
	} else {
		b.WriteString(" ")
		b.WriteString(m.filter)
	}
	b.WriteString("\n")
	b.WriteString(helpStyle.Render("Enter shell | Ctrl+L limpiar | Ctrl+D eliminar | Ctrl+N renombrar | Ctrl+O abrir | Esc salir"))
	b.WriteString("\n")
	b.WriteString(helpStyle.Render(fmt.Sprintf("Orden actual: %s (%s)", m.sortColumnTitle(m.sortBy), m.sortDirectionLabel())))
	b.WriteString("\n")
	b.WriteString(buttonStyle.Render(" Limpiar (Ctrl+L) | Eliminar (Ctrl+D) | Renombrar (Ctrl+N) | Abrir (Ctrl+O) "))
	b.WriteString("\n")

	if m.refreshing {
		b.WriteString(helpStyle.Render(fmt.Sprintf("Actualizando metadatos en segundo plano: %d/%d", m.refreshDone, m.refreshTotal)))
		b.WriteString("\n")
	} else if m.refreshDone > 0 && m.refreshTotal > 0 {
		b.WriteString(helpStyle.Render(fmt.Sprintf("Cache actualizada: %d/%d", m.refreshDone, m.refreshTotal)))
		b.WriteString("\n")
	}

	if m.refreshError != "" {
		b.WriteString(warnStyle.Render("Actualizacion parcial: " + m.refreshError))
		b.WriteString("\n")
	}

	if m.status != "" {
		if m.confirmingClean || m.confirmingDelete || m.renaming || m.selectingOpener {
			b.WriteString(warnStyle.Render(m.status))
		} else {
			b.WriteString(statusStyle.Render(m.status))
		}
		b.WriteString("\n")
	}

	if m.selectingOpener && len(m.openerOptions) > 0 {
		b.WriteString(helpStyle.Render("Openers detectados:"))
		b.WriteString("\n")
		for i, opener := range m.openerOptions {
			line := "  " + openerDisplayName(opener)
			if i == m.openerCursor {
				line = "> " + openerDisplayName(opener)
			}
			if i == m.openerCursor {
				b.WriteString(activeRowStyle.Render(line))
			} else {
				b.WriteString(rowStyle.Render(line))
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("\n")

	head := fmt.Sprintf(
		"%-*s %-*s %-*s %-*s %-*s %s",
		nameWidth, m.sortLabel(sortByName, "NAME", nameWidth),
		branchWidth, m.sortLabel(sortByBranch, "BRANCH", branchWidth),
		commitWidth, m.sortLabel(sortByCommit, "COMMIT", commitWidth),
		updatedWidth, m.sortLabel(sortByLastUpdated, "LAST UPDATED", updatedWidth),
		sizeWidth, m.sortLabel(sortBySize, "SIZE", sizeWidth),
		m.sortLabel(sortByPath, "PATH", m.pathWidth()),
	)
	b.WriteString(headerStyle.Render(head))
	b.WriteString("\n")

	if len(m.filtered) == 0 {
		b.WriteString(emptyStyle.Render("No hay proyectos para ese filtro."))
		b.WriteString("\n")
		return b.String()
	}

	start, end := m.visibleRange()
	pathWidth := m.pathWidth()
	for i := start; i < end; i++ {
		p := m.filtered[i]
		pathView := compactHomePath(p.Path)
		row := fmt.Sprintf(
			"%-*s %-*s %-*s %-*s %-*s %s",
			nameWidth, truncate(p.Name, nameWidth),
			branchWidth, truncate(p.Branch, branchWidth),
			commitWidth, truncate(p.Commit, commitWidth),
			updatedWidth, formatTS(p.LastUpdated),
			sizeWidth, disk.HumanBytes(p.SizeBytes),
			truncate(pathView, pathWidth),
		)

		if i == m.cursor {
			b.WriteString(activeRowStyle.Render(row))
		} else {
			b.WriteString(rowStyle.Render(row))
		}
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(helpStyle.Render(fmt.Sprintf("Mostrando %d de %d proyectos", len(m.filtered), len(m.projects))))

	return b.String()
}

func (m *model) applyFilter() {
	m.filtered = FilterProjects(m.projects, m.filter)

	m.sortFiltered()

	if m.cursor >= len(m.filtered) {
		m.cursor = len(m.filtered) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func FilterProjects(projects []pmodel.Project, filter string) []pmodel.Project {
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle == "" {
		return append([]pmodel.Project(nil), projects...)
	}

	filtered := make([]pmodel.Project, 0, len(projects))
	for _, p := range projects {
		pathView := compactHomePath(p.Path)
		haystack := strings.ToLower(p.Name + " " + p.Path + " " + pathView + " " + p.Branch + " " + p.Commit + " " + disk.HumanBytes(p.SizeBytes))
		if strings.Contains(haystack, needle) {
			filtered = append(filtered, p)
		}
	}

	return filtered
}

func (m *model) sortFiltered() {
	sort.SliceStable(m.filtered, func(i, j int) bool {
		cmp := compareProjects(m.filtered[i], m.filtered[j], m.sortBy)
		if cmp == 0 {
			cmp = compareStrings(m.filtered[i].Name, m.filtered[j].Name)
		}
		if m.sortDesc {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (m *model) setSortByDigit(digit string) {
	switch digit {
	case "1":
		m.setSortColumn(sortByName)
	case "2":
		m.setSortColumn(sortByBranch)
	case "3":
		m.setSortColumn(sortByCommit)
	case "4":
		m.setSortColumn(sortByLastUpdated)
	case "5":
		m.setSortColumn(sortBySize)
	case "6":
		m.setSortColumn(sortByPath)
	}
}

func (m *model) setSortColumn(col sortColumn) {
	if m.sortBy == col {
		m.sortDesc = !m.sortDesc
	} else {
		m.sortBy = col
		m.sortDesc = defaultSortDirection(col)
	}

	m.applyFilter()
}

func (m model) sortLabel(col sortColumn, title string, width int) string {
	if m.sortBy != col {
		return truncate(title, width)
	}

	marker := "^"
	if m.sortDesc {
		marker = "v"
	}

	return truncate(title+marker, width)
}

func (m model) sortColumnTitle(col sortColumn) string {
	switch col {
	case sortByName:
		return "NAME"
	case sortByBranch:
		return "BRANCH"
	case sortByCommit:
		return "COMMIT"
	case sortByLastUpdated:
		return "LAST UPDATED"
	case sortBySize:
		return "SIZE"
	case sortByPath:
		return "PATH"
	default:
		return "LAST UPDATED"
	}
}

func (m model) sortDirectionLabel() string {
	if m.sortDesc {
		return "desc"
	}
	return "asc"
}

func (m model) topLines() int {
	lines := 5
	if m.refreshing || (m.refreshDone > 0 && m.refreshTotal > 0) {
		lines++
	}
	if m.refreshError != "" {
		lines++
	}
	if m.status != "" {
		lines++
	}
	lines++
	return lines
}

func (m model) buttonY() int {
	return 4
}

func (m model) headerY() int {
	return m.topLines()
}

func (m model) firstRowY() int {
	return m.headerY() + 1
}

func (m model) pathWidth() int {
	width := m.width
	if width <= 0 {
		width = 130
	}

	pathWidth := width - (nameWidth + branchWidth + commitWidth + updatedWidth + sizeWidth + 5)
	if pathWidth < 22 {
		pathWidth = 22
	}
	return pathWidth
}

func (m model) visibleRange() (int, int) {
	height := m.height
	if height <= 0 {
		height = 30
	}

	maxRows := height - (m.topLines() + 3)
	if maxRows < 6 {
		maxRows = 6
	}

	start := 0
	if m.cursor >= maxRows {
		start = m.cursor - maxRows + 1
	}
	end := start + maxRows
	if end > len(m.filtered) {
		end = len(m.filtered)
	}
	return start, end
}

func columnRanges(pathWidth int) []colRange {
	x := 0
	ranges := make([]colRange, 0, 6)
	add := func(col sortColumn, width int) {
		ranges = append(ranges, colRange{col: col, start: x, width: width})
		x += width + 1
	}

	add(sortByName, nameWidth)
	add(sortByBranch, branchWidth)
	add(sortByCommit, commitWidth)
	add(sortByLastUpdated, updatedWidth)
	add(sortBySize, sizeWidth)
	ranges = append(ranges, colRange{col: sortByPath, start: x, width: pathWidth})

	return ranges
}

func defaultSortDirection(col sortColumn) bool {
	return col == sortByLastUpdated || col == sortBySize
}

func compareProjects(a, b pmodel.Project, col sortColumn) int {
	switch col {
	case sortByName:
		return compareStrings(a.Name, b.Name)
	case sortByBranch:
		return compareStrings(a.Branch, b.Branch)
	case sortByCommit:
		return compareStrings(a.Commit, b.Commit)
	case sortByLastUpdated:
		return compareInt64(a.LastUpdated, b.LastUpdated)
	case sortBySize:
		return compareInt64(a.SizeBytes, b.SizeBytes)
	case sortByPath:
		return compareStrings(a.Path, b.Path)
	default:
		return compareInt64(a.LastUpdated, b.LastUpdated)
	}
}

func compareStrings(a, b string) int {
	aa := strings.ToLower(a)
	bb := strings.ToLower(b)
	if aa < bb {
		return -1
	}
	if aa > bb {
		return 1
	}
	return 0
}

func compareInt64(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func detectedOpeners() []string {
	openers := make([]string, 0, 5)

	detectors := map[string]string{
		"codex":      "codex",
		"codium":     "codium",
		"opencode":   "opencode",
		"terminator": "terminator",
		"vscode":     "code",
		"zed":        "zed",
	}

	for label, bin := range detectors {
		if _, err := exec.LookPath(bin); err == nil {
			openers = append(openers, label)
		}
	}

	if _, err := exec.LookPath("xdg-open"); err == nil {
		openers = append(openers, "explorer")
	}

	sort.Strings(openers)
	return openers
}

func loadPreferredOpener() string {
	st, err := store.OpenDefaultReadOnly()
	if err != nil {
		return ""
	}
	defer st.Close()

	opener, err := st.PreferredOpener()
	if err != nil {
		return ""
	}

	return opener
}

func savePreferredOpener(opener string) error {
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	defer st.Close()

	return st.SavePreferredOpener(opener)
}

func deleteProjectByPath(path string) error {
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	defer st.Close()

	ok, err := st.DeleteByPath(path)
	if err != nil {
		return err
	}
	if !ok {
		return store.ErrNotFound
	}

	return nil
}

func renameProject(oldName, newName string) error {
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	defer st.Close()

	return st.Rename(oldName, newName)
}

func openProjectWith(path, opener string) error {
	var cmd *exec.Cmd
	switch opener {
	case "explorer":
		cmd = exec.Command("xdg-open", path)
	case "vscode":
		cmd = exec.Command("code", path)
	case "codium":
		cmd = exec.Command("codium", path)
	case "terminator":
		cmd = exec.Command("terminator", "--working-directory", path)
	default:
		cmd = exec.Command(opener, path)
		cmd.Dir = path
	}

	return cmd.Start()
}

func openerDisplayName(opener string) string {
	switch opener {
	case "vscode":
		return "VSCode (code)"
	case "codium":
		return "VSCodium (codium)"
	case "explorer":
		return "Explorer (xdg-open)"
	case "terminator":
		return "Terminator"
	default:
		return opener
	}
}

func normalizeOpenerAlias(opener string) string {
	switch opener {
	case "code":
		return "vscode"
	default:
		return opener
	}
}

func trimLastRune(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return string(r[:len(r)-1])
}

func truncate(s string, max int) string {
	if max <= 3 {
		r := []rune(s)
		if len(r) <= max {
			return s
		}
		return string(r[:max])
	}

	r := []rune(s)
	if len(r) <= max {
		return s
	}

	return string(r[:max-3]) + "..."
}

func formatTS(ts int64) string {
	if ts <= 0 {
		return "-"
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04")
}

func compactHomePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}

	cleanPath := filepath.Clean(path)
	cleanHome := filepath.Clean(home)
	if cleanPath == cleanHome {
		return "~"
	}

	prefix := cleanHome + string(filepath.Separator)
	if strings.HasPrefix(cleanPath, prefix) {
		return "~" + string(filepath.Separator) + strings.TrimPrefix(cleanPath, prefix)
	}

	return cleanPath
}
