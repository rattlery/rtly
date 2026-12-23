package fetch

import (
	"context"
	"fmt"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
)

type pin struct {
	version string
	path    string
}

func (c *Client) AddTree(ctx context.Context, dir, text string, direct bool) ([]Result, error) {
	spec, err := ParseSpec(text)
	if err != nil {
		return nil, err
	}

	file, err := lock.Read(dir)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	pins := pinsFrom(dir, file, spec.Full())

	root, err := c.install(ctx, dir, text)
	if err != nil {
		return nil, err
	}

	root.Direct = direct

	results, err := c.installDeps(ctx, dir, &root, pins)
	if err != nil {
		return nil, err
	}

	for i := range results {
		c.sayMoved(file, &results[i].Package)
		file = file.With(&results[i].Package)
	}

	err = lock.Write(dir, file)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	_, err = graph.Prune(dir)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	return results, nil
}

// sayMoved warns when the archive of a locked version is no longer the one rtly.lock named.
func (c *Client) sayMoved(file lock.File, next *lock.Package) {
	old, found := file.Find(next.Name)
	if found && old.Version == next.Version && old.SHA256 != next.SHA256 {
		c.notef(
			"Warning: %s@%s is not the archive rtly.lock named: it was %s and is now %s.",
			next.Name, next.Version, old.SHA256, next.SHA256,
		)
	}
}

func (c *Client) installDeps(
	ctx context.Context, dir string, root *Result, pins map[string]pin,
) ([]Result, error) {
	label := root.Name + "@" + root.Version

	err := claim(pins, root.Name, root.Version, label)
	if err != nil {
		return nil, err
	}

	results := []Result{*root}
	paths := map[string]string{root.Name: label}

	for next := 0; next < len(results); next++ {
		parent := &results[next].Package

		deps, _ := graph.ManifestDeps(dir, parent)

		for _, dep := range deps {
			path := paths[parent.Name] + " -> " + dep.Name + "@" + dep.Version

			if dep.Version == "" {
				return nil, Fail(ErrRefused, path+": a dependency must name its version")
			}

			err = claim(pins, dep.Name, dep.Version, path)
			if err != nil {
				return nil, err
			}

			if _, seen := paths[dep.Name]; seen {
				continue
			}

			paths[dep.Name] = path

			res, installErr := c.install(ctx, dir, dep.Name+"@"+dep.Version)
			if installErr != nil {
				return nil, fmt.Errorf("%s: %w", path, installErr)
			}

			results = append(results, res)
		}
	}

	return results, nil
}

func claim(pins map[string]pin, name, version, path string) error {
	have, found := pins[name]
	if !found {
		pins[name] = pin{version: version, path: path}

		return nil
	}

	if have.version == version {
		return nil
	}

	return Fail(ErrRefused, fmt.Sprintf(
		"%s needs two versions: %s and %s. rtly keeps one version of each package: "+
			"pin one of them to the same version, or remove one",
		name, have.path, path,
	))
}

func pinsFrom(dir string, file lock.File, skip string) map[string]pin {
	pins := map[string]pin{}

	for _, row := range file.Packages {
		if row.Name == skip {
			continue
		}

		label := row.Name + "@" + row.Version

		if row.Direct {
			pins[row.Name] = pin{version: row.Version, path: label + " (rtly.lock)"}
		}

		deps, _ := graph.ManifestDeps(dir, &row)
		for _, dep := range deps {
			if _, held := pins[dep.Name]; !held {
				pins[dep.Name] = pin{
					version: dep.Version,
					path:    label + " -> " + dep.Name + "@" + dep.Version,
				}
			}
		}
	}

	return pins
}

func MissingDeps(dir string, file lock.File, row *lock.Package) bool {
	deps, ok := graph.ManifestDeps(dir, row)
	if !ok {
		return false
	}

	for _, dep := range deps {
		if _, found := file.Find(dep.Name); !found {
			return true
		}
	}

	return false
}
