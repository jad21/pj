package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/jad21/pj/internal/disk"
	"github.com/jad21/pj/internal/gitmeta"
	"github.com/jad21/pj/internal/model"
	"github.com/jad21/pj/internal/store"
	"github.com/jad21/pj/internal/tui"
	"github.com/spf13/cobra"
)

func NewRootCmd() *cobra.Command {
	var pathOnly bool

	cmd := &cobra.Command{
		Use:          "pj [name]",
		Short:        "Control local de proyectos",
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return runTUI(cmd, pathOnly, "")
			}

			name := strings.TrimSpace(args[0])
			if name == "" {
				return fmt.Errorf("el nombre es obligatorio")
			}

			var project model.Project
			err := withStoreReadOnly(func(st *store.BoltStore) error {
				if st == nil {
					return store.ErrNotFound
				}

				p, err := st.GetByName(name)
				if err != nil {
					return err
				}

				project = p
				return nil
			})
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					matches, matchErr := projectsMatching(name)
					if matchErr != nil {
						return matchErr
					}

					if len(matches) == 1 {
						if pathOnly || isOutputPiped() {
							fmt.Fprintln(cmd.OutOrStdout(), matches[0].Path)
							return nil
						}
						return openShellInPath(matches[0].Path)
					}

					if pathOnly || isOutputPiped() {
						return fmt.Errorf("proyecto %q no encontrado", name)
					}
					return runTUI(cmd, pathOnly, name)
				}
				return err
			}

			if pathOnly || isOutputPiped() {
				fmt.Fprintln(cmd.OutOrStdout(), project.Path)
				return nil
			}

			return openShellInPath(project.Path)
		},
	}

	cmd.ValidArgsFunction = completeProjectNames

	cmd.AddCommand(newAddCmd())
	cmd.AddCommand(newDelCmd())
	cmd.AddCommand(newRenameCmd())
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newNamesCmd())
	cmd.AddCommand(newLastCmd())
	cmd.AddCommand(newTrackCmd())
	cmd.Flags().BoolVarP(&pathOnly, "path", "p", false, "Imprime solo la ruta y no abre shell")

	return cmd
}

func completeProjectNames(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	projects, err := loadProjectsCached()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	needle := strings.ToLower(strings.TrimSpace(toComplete))
	names := make([]string, 0, len(projects))
	for _, project := range projects {
		if needle == "" || strings.HasPrefix(strings.ToLower(project.Name), needle) {
			names = append(names, project.Name)
		}
	}

	sort.Strings(names)
	return names, cobra.ShellCompDirectiveNoFileComp
}

func projectsMatching(filter string) ([]model.Project, error) {
	projects, err := loadProjectsCached()
	if err != nil {
		return nil, err
	}

	return tui.FilterProjects(projects, filter), nil
}

func newAddCmd() *cobra.Command {
	var addAllDirs bool

	cmd := &cobra.Command{
		Use:   "add [path ...]",
		Short: "Agrega un proyecto local",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rawPaths := args
			if len(rawPaths) == 0 {
				rawPaths = []string{"."}
			}

			paths := make([]string, 0, len(rawPaths))
			for _, rawPath := range rawPaths {
				path, err := normalizePath(rawPath, true)
				if err != nil {
					return err
				}
				paths = append(paths, path)
			}

			if addAllDirs {
				return addAllDirectories(cmd, paths)
			}

			return addSpecificPaths(cmd, paths)
		},
	}

	cmd.Flags().BoolVarP(&addAllDirs, "all", "a", false, "Agrega todos los directorios del path base (como ls)")

	return cmd
}

func newDelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "del <name|path>",
		Short: "Elimina un proyecto",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.TrimSpace(args[0])
			if target == "" {
				return fmt.Errorf("el nombre o la ruta son obligatorios")
			}

			return withStore(func(st *store.BoltStore) error {
				if ok, err := st.DeleteByName(target); err != nil {
					return err
				} else if ok {
					fmt.Fprintf(cmd.OutOrStdout(), "eliminado %s\n", target)
					return nil
				}

				path, err := normalizePath(target, false)
				if err != nil {
					return err
				}

				if ok, err := st.DeleteByPath(path); err != nil {
					return err
				} else if ok {
					fmt.Fprintf(cmd.OutOrStdout(), "eliminado %s\n", displayPath(path))
					return nil
				}

				return fmt.Errorf("proyecto %q no encontrado por nombre o ruta", target)
			})
		},
	}

	return cmd
}

func newRenameCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rename <old> <new>",
		Short: "Renombra un proyecto",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			oldName := strings.TrimSpace(args[0])
			newName := strings.TrimSpace(args[1])
			if oldName == "" || newName == "" {
				return fmt.Errorf("los nombres anterior y nuevo son obligatorios")
			}

			return withStore(func(st *store.BoltStore) error {
				if err := st.Rename(oldName, newName); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "renamed %s -> %s\n", oldName, newName)
				return nil
			})
		},
	}

	return cmd
}

func newListCmd() *cobra.Command {
	var refresh bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "Lista proyectos y metadatos",
		RunE: func(cmd *cobra.Command, _ []string) error {
			projects, err := loadProjectsCached()
			if err != nil {
				return err
			}

			if refresh {
				if err := refreshProjectsAndPersist(projects, nil); err != nil {
					return err
				}
			}

			return printList(cmd.OutOrStdout(), projects)
		},
	}

	cmd.Flags().BoolVar(&refresh, "refresh", false, "Recalcula metadatos antes de listar")

	return cmd
}

func newNamesCmd() *cobra.Command {
	var cached bool

	cmd := &cobra.Command{
		Use:    "names",
		Short:  "Lista nombres de proyectos",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projects, err := loadProjectsCached()
			if err != nil {
				return err
			}

			if !cached {
				if err := refreshProjectsAndPersist(projects, nil); err != nil {
					return err
				}
			}

			names := make([]string, 0, len(projects))
			for _, p := range projects {
				names = append(names, p.Name)
			}
			sort.Strings(names)

			for _, name := range names {
				fmt.Fprintln(cmd.OutOrStdout(), name)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&cached, "cached", true, "Usa datos de cache sin refrescar")

	return cmd
}

func newLastCmd() *cobra.Command {
	var pathOnly bool

	cmd := &cobra.Command{
		Use:   "last",
		Short: "Abre shell en la ultima ruta usada",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var lastPath string
			err := withStoreReadOnly(func(st *store.BoltStore) error {
				if st == nil {
					return store.ErrNotFound
				}

				p, err := st.LastPath()
				if err != nil {
					return err
				}

				lastPath = p
				return nil
			})
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("no hay ruta previa guardada")
				}
				return err
			}

			if pathOnly || isOutputPiped() {
				fmt.Fprintln(cmd.OutOrStdout(), lastPath)
				return nil
			}

			return openShellInPath(lastPath)
		},
	}

	cmd.Flags().BoolVarP(&pathOnly, "path", "p", false, "Imprime solo la ruta y no abre shell")

	return cmd
}

func newTrackCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "__track <path>",
		Short:  "Guarda ruta activa para sesion siguiente",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			path, err := normalizePath(args[0], false)
			if err != nil {
				return err
			}

			return withStore(func(st *store.BoltStore) error {
				return st.SaveLastPath(path)
			})
		},
	}

	return cmd
}

func runTUI(cmd *cobra.Command, pathOnly bool, initialFilter string) error {
	projects, err := loadProjectsCached()
	if err != nil {
		return err
	}

	cleanFn := func(project model.Project) (model.Project, string, error) {
		result, cleanErr := disk.CleanProjectRoot(project.Path, disk.DefaultCleanTargets)
		refreshOne(&project)

		saveErr := withStore(func(st *store.BoltStore) error {
			return st.Add(project)
		})
		if saveErr != nil {
			return project, "", saveErr
		}

		if cleanErr != nil {
			message := fmt.Sprintf("Limpieza parcial: %s liberados", disk.HumanBytes(result.FreedBytes))
			return project, message, cleanErr
		}

		if len(result.Removed) == 0 {
			return project, "No se encontraron carpetas para limpiar.", nil
		}

		message := fmt.Sprintf("Limpieza completada: %s liberados (%s)", disk.HumanBytes(result.FreedBytes), strings.Join(result.Removed, ", "))
		return project, message, nil
	}

	refreshFn := func(snapshot []model.Project) <-chan tui.RefreshEvent {
		return startBackgroundRefresh(snapshot)
	}

	selectedPath, err := tui.RunWithFilter(projects, cleanFn, refreshFn, initialFilter)
	if err != nil {
		return err
	}

	if selectedPath != "" {
		if pathOnly || isOutputPiped() {
			fmt.Fprintln(cmd.OutOrStdout(), selectedPath)
			return nil
		}

		return openShellInPath(selectedPath)
	}

	return nil
}

func openShellInPath(path string) error {
	if err := saveLastPath(path); err != nil {
		return err
	}

	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/bash"
	}

	command := exec.Command(shell, "-ic", shellEnterCommand(path, shell))
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	env := os.Environ()
	if tracker := promptTrackerEnv(shell); tracker != "" {
		env = append(env, tracker)
	}
	command.Env = env

	if err := command.Run(); err != nil {
		return fmt.Errorf("abrir shell en %s: %w", path, err)
	}

	return nil
}

func shellEnterCommand(path string, shell string) string {
	return fmt.Sprintf("cd %s && exec %s", shellSingleQuote(path), shellSingleQuote(shell))
}

func shellSingleQuote(value string) string {
	if value == "" {
		return "''"
	}

	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func saveLastPath(path string) error {
	normalized, err := normalizePath(path, false)
	if err != nil {
		return err
	}

	return withStore(func(st *store.BoltStore) error {
		return st.SaveLastPath(normalized)
	})
}

func promptTrackerEnv(shell string) string {
	base := strings.ToLower(filepath.Base(shell))
	if !strings.Contains(base, "bash") {
		return ""
	}

	executable, err := os.Executable()
	if err != nil {
		return ""
	}

	trackerCommand := fmt.Sprintf("\"%s\" __track \"$PWD\" >/dev/null 2>&1", escapeForDoubleQuotes(executable))
	existing := strings.TrimSpace(os.Getenv("PROMPT_COMMAND"))
	if existing != "" {
		trackerCommand = trackerCommand + ";" + existing
	}

	return "PROMPT_COMMAND=" + trackerCommand
}

func escapeForDoubleQuotes(value string) string {
	escaped := strings.ReplaceAll(value, "\\", "\\\\")
	return strings.ReplaceAll(escaped, "\"", "\\\"")
}

func isOutputPiped() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeCharDevice == 0
}

func loadProjectsCached() ([]model.Project, error) {
	projects := make([]model.Project, 0)

	err := withStoreReadOnly(func(st *store.BoltStore) error {
		if st == nil {
			return nil
		}

		list, err := st.List()
		if err != nil {
			return err
		}

		projects = list
		return nil
	})
	if err != nil {
		return nil, err
	}

	sortByRecent(projects)

	return projects, nil
}

func startBackgroundRefresh(projects []model.Project) <-chan tui.RefreshEvent {
	snapshot := append([]model.Project(nil), projects...)
	out := make(chan tui.RefreshEvent, len(snapshot)+1)

	go func() {
		defer close(out)
		total := len(snapshot)
		if total == 0 {
			out <- tui.RefreshEvent{Done: true, Total: 0}
			return
		}

		err := refreshProjectsAndPersist(snapshot, func(project model.Project, completed, total int) {
			out <- tui.RefreshEvent{Project: project, Completed: completed, Total: total}
		})

		event := tui.RefreshEvent{Done: true, Completed: total, Total: total}
		if err != nil {
			event.Error = err.Error()
		}
		out <- event
	}()

	return out
}

type refreshedProject struct {
	idx     int
	project model.Project
}

func refreshProjectsAndPersist(projects []model.Project, onUpdate func(project model.Project, completed int, total int)) error {
	if len(projects) == 0 {
		return nil
	}

	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if workers > len(projects) {
		workers = len(projects)
	}

	jobs := make(chan int)
	results := make(chan refreshedProject, len(projects))
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				project := projects[idx]
				refreshOne(&project)
				results <- refreshedProject{idx: idx, project: project}
			}
		}()
	}

	for i := range projects {
		jobs <- i
	}
	close(jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	var errs []error
	st, err := store.OpenDefault()
	if err != nil {
		errs = append(errs, err)
	}

	completed := 0
	total := len(projects)
	for result := range results {
		projects[result.idx] = result.project
		completed++

		if onUpdate != nil {
			onUpdate(result.project, completed, total)
		}

		if st != nil {
			if saveErr := st.Add(result.project); saveErr != nil {
				errs = append(errs, saveErr)
			}
		}
	}

	if st != nil {
		if closeErr := st.Close(); closeErr != nil {
			errs = append(errs, closeErr)
		}
	}

	sortByRecent(projects)
	return errors.Join(errs...)
}

func refreshOne(p *model.Project) {
	branch, commit, updated := gitmeta.Collect(p.Path)
	projectSize, err := disk.DirSize(p.Path)
	if err != nil {
		projectSize = 0
	}

	p.Branch = branch
	p.Commit = commit
	p.LastUpdated = updated
	p.SizeBytes = projectSize
}

func sortByRecent(projects []model.Project) {
	sort.SliceStable(projects, func(i, j int) bool {
		if projects[i].LastUpdated == projects[j].LastUpdated {
			return projects[i].Name < projects[j].Name
		}
		return projects[i].LastUpdated > projects[j].LastUpdated
	})
}

func addSpecificPaths(cmd *cobra.Command, paths []string) error {
	prepared := make([]model.Project, 0, len(paths))
	for _, path := range paths {
		project := model.Project{Path: path}
		refreshOne(&project)
		prepared = append(prepared, project)
	}

	return addPreparedBatch(cmd, prepared, len(paths) > 1)
}

func addAllDirectories(cmd *cobra.Command, basePaths []string) error {
	directories := make([]string, 0)
	for _, basePath := range basePaths {
		children, err := listImmediateDirectories(basePath)
		if err != nil {
			return err
		}
		directories = append(directories, children...)
	}

	if len(directories) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No se encontraron directorios para agregar.")
		return nil
	}

	prepared := make([]model.Project, 0, len(directories))
	for _, dir := range directories {
		project := model.Project{Path: dir}
		refreshOne(&project)
		prepared = append(prepared, project)
	}

	return addPreparedBatch(cmd, prepared, true)
}

func addPreparedBatch(cmd *cobra.Command, prepared []model.Project, showSummary bool) error {
	return withStore(func(st *store.BoltStore) error {
		addedCount := 0
		skippedCount := 0

		for i := range prepared {
			added, existingName, err := addPreparedProject(st, &prepared[i])
			if err != nil {
				return err
			}

			pathView := displayPath(prepared[i].Path)
			if !added {
				skippedCount++
				if showSummary {
					fmt.Fprintf(cmd.OutOrStdout(), "ya registrado como %s (%s)\n", existingName, pathView)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "ya registrado como %s\n", existingName)
				}
				continue
			}

			addedCount++
			fmt.Fprintf(cmd.OutOrStdout(), "agregado %s -> %s\n", prepared[i].Name, pathView)
		}

		if showSummary {
			fmt.Fprintf(cmd.OutOrStdout(), "resumen: %d agregados, %d omitidos\n", addedCount, skippedCount)
		}

		return nil
	})
}

func listImmediateDirectories(basePath string) ([]string, error) {
	entries, err := os.ReadDir(basePath)
	if err != nil {
		return nil, err
	}

	directories := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}

		directories = append(directories, filepath.Join(basePath, name))
	}

	sort.Strings(directories)
	return directories, nil
}

func addPreparedProject(st *store.BoltStore, project *model.Project) (bool, string, error) {
	if existing, err := st.GetByPath(project.Path); err == nil {
		return false, existing.Name, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, "", err
	}

	if existingName, err := findEquivalentProjectBySymlink(st, project.Path); err != nil {
		return false, "", err
	} else if existingName != "" {
		return false, existingName, nil
	}

	name, err := uniqueName(st, project.Path)
	if err != nil {
		return false, "", err
	}

	project.Name = name
	if err := st.Add(*project); err != nil {
		return false, "", err
	}

	return true, "", nil
}

func printList(out io.Writer, projects []model.Project) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAME\tSIZE\tPATH\tBRANCH\tCOMMIT\tLAST UPDATED"); err != nil {
		return err
	}
	for _, p := range projects {
		if _, err := fmt.Fprintf(
			tw,
			"%s\t%s\t%s\t%s\t%s\t%s\n",
			p.Name,
			disk.HumanBytes(p.SizeBytes),
			displayPath(p.Path),
			p.Branch,
			p.Commit,
			formatTimestamp(p.LastUpdated),
		); err != nil {
			return err
		}
	}
	return tw.Flush()
}

func withStore(fn func(st *store.BoltStore) error) error {
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(st)
}

func withStoreReadOnly(fn func(st *store.BoltStore) error) error {
	st, err := store.OpenDefaultReadOnly()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fn(nil)
		}
		return err
	}
	defer st.Close()
	return fn(st)
}

func uniqueName(st *store.BoltStore, path string) (string, error) {
	base := strings.TrimSpace(filepath.Base(path))
	if base == "" || base == string(filepath.Separator) {
		base = "proyecto"
	}

	if _, err := st.GetByName(base); errors.Is(err, store.ErrNotFound) {
		return base, nil
	} else if err != nil {
		return "", err
	}

	candidateBase := base
	dir := filepath.Dir(path)
	for {
		parent := strings.TrimSpace(filepath.Base(dir))
		if parent == "" || parent == "." || parent == string(filepath.Separator) {
			break
		}

		candidateBase = fmt.Sprintf("%s_%s", parent, candidateBase)
		if _, err := st.GetByName(candidateBase); errors.Is(err, store.ErrNotFound) {
			return candidateBase, nil
		} else if err != nil {
			return "", err
		}

		nextDir := filepath.Dir(dir)
		if nextDir == dir {
			break
		}
		dir = nextDir
	}

	base = candidateBase

	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		if _, err := st.GetByName(candidate); errors.Is(err, store.ErrNotFound) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
}

func normalizePath(raw string, requireDir bool) (string, error) {
	if strings.TrimSpace(raw) == "" {
		raw = "."
	}

	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = filepath.Clean(resolved)
	}

	if requireDir {
		info, err := os.Stat(abs)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s no es un directorio", abs)
		}
	}

	return abs, nil
}

func formatTimestamp(ts int64) string {
	if ts <= 0 {
		return "-"
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04")
}

func displayPath(path string) string {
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

func findEquivalentProjectBySymlink(st *store.BoltStore, incomingPath string) (string, error) {
	incomingResolved, ok := resolvePathForCompare(incomingPath)
	if !ok {
		return "", nil
	}

	projects, err := st.List()
	if err != nil {
		return "", err
	}

	for _, existing := range projects {
		resolved, exists := resolvePathForCompare(existing.Path)
		if !exists {
			continue
		}

		if resolved == incomingResolved {
			return existing.Name, nil
		}
	}

	return "", nil
}

func resolvePathForCompare(path string) (string, bool) {
	cleanPath := filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return "", false
	}

	return filepath.Clean(resolved), true
}
