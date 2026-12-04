/*
 * SPDX-FileCopyrightText: Copyright (c) 2003 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
 * SPDX-License-Identifier: Apache-2.0
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package gontainer

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestRegistryRegisterFactory tests corresponding registry method.
func TestRegistryRegisterFactory(t *testing.T) {
	fun := func(a, b, c string) (int, error) {
		return 1, nil
	}

	option := NewFactory(fun)
	registry := &registry{}
	equal(t, option.apply(registry), nil)
	factory := registry.factories[0]
	equal(t, factory.funcValue.IsValid(), true)
	equal(t, factory.funcValue.Kind(), reflect.Func)
}

// TestRegistryValidateFactories tests corresponding registry method.
func TestRegistryValidateFactories(t *testing.T) {
	tests := []struct {
		name    string
		options []Option
		wantErr func(t *testing.T, err error)
	}{
		{
			name: "NoValidationErrors",
			options: []Option{
				NewFactory(func(bool) (int, error) { return 1, nil }),
				NewFactory(func(string) (bool, error) { return true, nil }),
				NewFactory(func() (string, error) { return "s", nil }),
				NewEntrypoint(func(int, bool, string) {}),
			},
			wantErr: func(t *testing.T, err error) {
				equal(t, err, nil)
			},
		},
		{
			name: "ServiceNotResolvedError",
			options: []Option{
				NewFactory(func(bool) (int, error) { return 0, nil }),
				NewFactory(func(string) (int32, error) { return 0, nil }),
				NewEntrypoint(func(int, int32) {}),
			},
			wantErr: func(t *testing.T, err error) {
				equal(t, errors.Is(err, ErrDependencyNotResolved), true)

				unwrap, ok := err.(interface{ Unwrap() []error })
				equal(t, ok, true)
				errs := unwrap.Unwrap()
				equal(t, len(errs), 2)

				equal(t, errors.Is(errs[0], ErrDependencyNotResolved), true)
				equal(t, normalizeSourceLines(errs[0].Error()), ""+
					"dependency not resolved: bool\n\n"+
					"Traceback:\n"+
					"  Factory for int")

				equal(t, errors.Is(errs[1], ErrDependencyNotResolved), true)
				equal(t, normalizeSourceLines(errs[1].Error()), ""+
					"dependency not resolved: string\n\n"+
					"Traceback:\n"+
					"  Factory for int32")
			},
		},
		{
			name: "ServiceDuplicatedError",
			options: []Option{
				NewFactory(func() (string, error) { return "s1", nil }),
				NewFactory(func() (string, error) { return "s2", nil }),
				NewEntrypoint(func(string) {}),
			},
			wantErr: func(t *testing.T, err error) {
				equal(t, errors.Is(err, ErrFactoryTypeDuplicated), true)

				unwrap, ok := err.(interface{ Unwrap() []error })
				equal(t, ok, true)
				errs := unwrap.Unwrap()
				equal(t, len(errs), 2)

				equal(t, errors.Is(errs[0], ErrFactoryTypeDuplicated), true)
				equal(t, normalizeSourceLines(errs[0].Error()), ""+
					"factory type duplicated: string\n\n"+
					"Traceback:\n"+
					"  Factory for string")

				equal(t, errors.Is(errs[1], ErrFactoryTypeDuplicated), true)
				equal(t, normalizeSourceLines(errs[1].Error()), ""+
					"factory type duplicated: string\n\n"+
					"Traceback:\n"+
					"  Factory for string")
			},
		},
		{
			name: "CircularDependencyErrors",
			options: []Option{
				NewFactory(func(bool) (int, error) { return 1, nil }),
				NewFactory(func(string) (bool, error) { return true, nil }),
				NewFactory(func(int) (string, error) { return "s", nil }),
				NewEntrypoint(func(int, bool, string) {}),
			},
			wantErr: func(t *testing.T, err error) {
				equal(t, errors.Is(err, ErrCircularDependency), true)

				unwrap, ok := err.(interface{ Unwrap() []error })
				equal(t, ok, true)
				errs := unwrap.Unwrap()
				equal(t, len(errs), 3)

				equal(t, errors.Is(errs[0], ErrCircularDependency), true)
				equal(t, normalizeSourceLines(errs[0].Error()), ""+
					"circular dependency\n\n"+
					"Traceback:\n"+
					"  Factory for int")

				equal(t, errors.Is(errs[1], ErrCircularDependency), true)
				equal(t, normalizeSourceLines(errs[1].Error()), ""+
					"circular dependency\n\n"+
					"Traceback:\n"+
					"  Factory for bool")

				equal(t, errors.Is(errs[2], ErrCircularDependency), true)
				equal(t, normalizeSourceLines(errs[2].Error()), ""+
					"circular dependency\n\n"+
					"Traceback:\n"+
					"  Factory for string")
			},
		},
		{
			name: "ComplexErrors",
			options: []Option{
				NewFactory(func(struct{ X int }) string { return "s1" }),  // not resolved, duplicate
				NewFactory(func(bool) (int, error) { return 1, nil }),     // cycle
				NewFactory(func(int) (bool, error) { return true, nil }),  // cycle
				NewFactory(func() string { return "s2" }),                 // duplicate
				NewEntrypoint(func(struct{ X int }) error { return nil }), // not resolved
			},
			wantErr: func(t *testing.T, err error) {
				equal(t, errors.Is(err, ErrDependencyNotResolved), true)
				equal(t, errors.Is(err, ErrFactoryTypeDuplicated), true)
				equal(t, errors.Is(err, ErrCircularDependency), true)

				unwrap, ok := err.(interface{ Unwrap() []error })
				equal(t, ok, true)
				errs := unwrap.Unwrap()
				equal(t, len(errs), 6)

				equal(t, errors.Is(errs[0], ErrDependencyNotResolved), true)
				equal(t, normalizeSourceLines(errs[0].Error()), ""+
					"dependency not resolved: struct { X int }\n\n"+
					"Traceback:\n"+
					"  Factory for string")

				equal(t, errors.Is(errs[1], ErrDependencyNotResolved), true)
				equal(t, normalizeSourceLines(errs[1].Error()), ""+
					"dependency not resolved: struct { X int }\n\n"+
					"Traceback:\n"+
					"  Entrypoint")

				equal(t, errors.Is(errs[2], ErrFactoryTypeDuplicated), true)
				equal(t, normalizeSourceLines(errs[2].Error()), ""+
					"factory type duplicated: string\n\n"+
					"Traceback:\n"+
					"  Factory for string")

				equal(t, errors.Is(errs[3], ErrFactoryTypeDuplicated), true)
				equal(t, normalizeSourceLines(errs[3].Error()), ""+
					"factory type duplicated: string\n\n"+
					"Traceback:\n"+
					"  Factory for string")

				equal(t, errors.Is(errs[4], ErrCircularDependency), true)
				equal(t, normalizeSourceLines(errs[4].Error()), ""+
					"circular dependency\n\n"+
					"Traceback:\n"+
					"  Factory for int")

				equal(t, errors.Is(errs[5], ErrCircularDependency), true)
				equal(t, normalizeSourceLines(errs[5].Error()), ""+
					"circular dependency\n\n"+
					"Traceback:\n"+
					"  Factory for bool")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := &registry{}
			for _, option := range tt.options {
				equal(t, option.apply(registry), nil)
			}
			tt.wantErr(t, registry.validateRegistry())
		})
	}
}

// cycA, cycB and cycC model a dependency graph where an acyclic factory (cycA)
// can reach a cycle (cycB <-> cycC) that does not include it.
type (
	cycA int
	cycB int
	cycC int
)

// TestRegistryValidateCycle ensures cycle validation terminates properly.
func TestRegistryValidateCycle(t *testing.T) {
	registry := &registry{}
	options := []Option{
		// Acyclic root, registered first, depends on the cycle below.
		NewFactory(func(cycB) cycA { return 0 }),

		// cycB and cycC form a cycle that does not involve cycA.
		NewFactory(func(cycC) cycB { return 0 }),
		NewFactory(func(cycB) cycC { return 0 }),

		NewEntrypoint(func(cycA) {}),
	}
	for _, option := range options {
		equal(t, option.apply(registry), nil)
	}

	done := make(chan error, 1)
	go func() { done <- registry.validateRegistry() }()

	select {
	case err := <-done:
		equal(t, errors.Is(err, ErrCircularDependency), true)
	case <-time.After(5 * time.Second):
		t.Fatal("validateRegistry did not terminate: the cycle walk looped")
	}
}

// greeter and its implementations exercise regular interface resolution with more
// than one candidate.
type greeter interface{ greet() string }

// englishGreeter is the first registered greeter implementation.
type englishGreeter struct{}

// greet returns the English greeting.
func (englishGreeter) greet() string { return "hello" }

// frenchGreeter is the second registered greeter implementation.
type frenchGreeter struct{}

// greet returns the French greeting.
func (frenchGreeter) greet() string { return "bonjour" }

// TestRegistryResolveInterfaceSingle verifies that resolving an interface as a regular
// dependency returns the first registered implementation and does not spawn the others.
func TestRegistryResolveInterfaceSingle(t *testing.T) {
	var englishSpawned, frenchSpawned atomic.Int32
	var got string

	err := Run(
		NewFactory(func() englishGreeter { englishSpawned.Add(1); return englishGreeter{} }),
		NewFactory(func() frenchGreeter { frenchSpawned.Add(1); return frenchGreeter{} }),
		NewEntrypoint(func(g greeter) { got = g.greet() }),
	)

	equal(t, err, nil)
	equal(t, got, "hello")
	equal(t, englishSpawned.Load(), int32(1))
	equal(t, frenchSpawned.Load(), int32(0))
}

// TestRegistryResolveInterfaceMultiple verifies that resolving an interface through
// Multiple returns every registered implementation and spawns all of them.
func TestRegistryResolveInterfaceMultiple(t *testing.T) {
	var englishSpawned, frenchSpawned atomic.Int32
	var got []string

	err := Run(
		NewFactory(func() englishGreeter { englishSpawned.Add(1); return englishGreeter{} }),
		NewFactory(func() frenchGreeter { frenchSpawned.Add(1); return frenchGreeter{} }),
		NewEntrypoint(func(greeters Multiple[greeter]) {
			for _, g := range greeters {
				got = append(got, g.greet())
			}
		}),
	)

	equal(t, err, nil)
	equal(t, len(got), 2)
	equal(t, got[0], "hello")
	equal(t, got[1], "bonjour")
	equal(t, englishSpawned.Load(), int32(1))
	equal(t, frenchSpawned.Load(), int32(1))
}

// politeGreeter is a greeter implementation that wraps another greeter.
type politeGreeter struct{ inner greeter }

// greet returns the wrapped greeting with an exclamation mark.
func (p politeGreeter) greet() string { return p.inner.greet() + "!" }

// TestRegistryValidateInterfaceWrapper verifies that the cycle check follows the
// implementations an interface dependency resolves to.
func TestRegistryValidateInterfaceWrapper(t *testing.T) {
	t.Run("RegularResolvesToImplementation", func(t *testing.T) {
		var got string

		err := Run(
			NewFactory(func() englishGreeter { return englishGreeter{} }),
			NewFactory(func(g greeter) politeGreeter { return politeGreeter{inner: g} }),
			NewEntrypoint(func(p politeGreeter) { got = p.greet() }),
		)

		equal(t, err, nil)
		equal(t, got, "hello!")
	})

	t.Run("RegularResolvesToWrapper", func(t *testing.T) {
		err := Run(
			NewFactory(func(g greeter) politeGreeter { return politeGreeter{inner: g} }),
			NewFactory(func() englishGreeter { return englishGreeter{} }),
			NewEntrypoint(func(p politeGreeter) {}),
		)

		equal(t, errors.Is(err, ErrCircularDependency), true)
	})

	t.Run("OptionalResolvesToImplementation", func(t *testing.T) {
		var got string

		err := Run(
			NewFactory(func() englishGreeter { return englishGreeter{} }),
			NewFactory(func(g Optional[greeter]) politeGreeter { return politeGreeter{inner: g.Get()} }),
			NewEntrypoint(func(p politeGreeter) { got = p.greet() }),
		)

		equal(t, err, nil)
		equal(t, got, "hello!")
	})

	t.Run("MultipleIncludesWrapper", func(t *testing.T) {
		err := Run(
			NewFactory(func() englishGreeter { return englishGreeter{} }),
			NewFactory(func(gs Multiple[greeter]) politeGreeter { return politeGreeter{inner: gs[0]} }),
			NewEntrypoint(func(p politeGreeter) {}),
		)

		equal(t, errors.Is(err, ErrCircularDependency), true)
	})
}

// TestRegistryInvokeFunctions tests corresponding registry method.
func TestRegistryInvokeFunctions(t *testing.T) {
	registry := &registry{}
	invoked := atomic.Bool{}

	equal(t, NewFactory(func() bool { return true }).apply(registry), nil)
	equal(t, NewEntrypoint(func(_ bool) { invoked.Store(true) }).apply(registry), nil)

	factory := registry.factories[0]
	equal(t, registry.invokeEntrypoints(), nil)
	equal(t, factory.isSpawned, true)
	equal(t, len(factory.outValues), 1)
	equal(t, factory.outValues[0].Interface(), true)
	equal(t, factory.getOutValue().Interface(), true)
	equal(t, invoked.Load(), true)
}

// TestRegistryResolveParallel tests corresponding registry method.
// This test must be run with the race detector (`-race` flag).
func TestRegistryResolveParallel(t *testing.T) {
	invocations := atomic.Int32{}
	source := NewFactory(func() bool {
		invocations.Add(1)
		time.Sleep(10 * time.Millisecond)
		return true
	})

	registry := &registry{}

	equal(t, source.apply(registry), nil)
	factory := registry.factories[0]

	wg := sync.WaitGroup{}
	wg.Add(10)
	for x := 0; x < 10; x++ {
		go func() {
			values, err := registry.resolveByType(reflect.TypeOf(true), false, nil)
			equal(t, err, nil)
			equal(t, values[0].Interface(), true)
			wg.Done()
		}()
	}

	wg.Wait()
	equal(t, factory.getIsSpawned(), true)
	equal(t, invocations.Load(), int32(1))
}

// TestRegistryResolveFuncServices tests resolving of func services.
func TestRegistryResolveFuncServices(t *testing.T) {
	func1Calls := atomic.Int64{}
	func2Calls := atomic.Int64{}
	fact3Calls := atomic.Int64{}

	options := []Option{
		NewFactory(func() func() int {
			return func() int {
				func1Calls.Add(1)
				return 42
			}
		}),
		NewFactory(func() func(string) string {
			return func(str string) string {
				func2Calls.Add(1)
				return str + " test"
			}
		}),
		NewEntrypoint(func(
			fn1 func() int,
			fn2 func(string) string,
			fn3 func(string) string,
		) {
			fact3Calls.Add(1)
			equal(t, fn1(), 42)
			equal(t, fn2("hello"), "hello test")
			equal(t, fn3("world"), "world test")
			equal(t, fn3("universe"), "universe test")
		}),
	}

	registry := &registry{}
	for _, option := range options {
		equal(t, option.apply(registry), nil)
	}

	err := registry.invokeEntrypoints()
	equal(t, err, nil)

	err = registry.closeFactories()
	equal(t, err, nil)

	equal(t, func1Calls.Load(), int64(1))
	equal(t, func2Calls.Load(), int64(3))
	equal(t, fact3Calls.Load(), int64(1))
}

// TestRegistryResolveWithErrors tests corresponding registry method.
func TestRegistryResolveWithErrors(t *testing.T) {
	source := NewFactory(func() (bool, error) {
		return true, errors.New("some function-specific error message")
	})

	registry := &registry{}
	equal(t, source.apply(registry), nil)

	value, err := registry.resolveService(reflect.TypeOf(true), nil)
	equal(t, err != nil, true)
	equal(t, value.IsValid(), false)
	equal(t, normalizeSourceLines(fmt.Sprint(err)), ""+
		"some function-specific error message\n\n"+
		"Traceback:\n"+
		"  Factory for bool")
	equal(t, errors.Is(err, ErrFactoryReturnedError), true)
}

// TestRegistryInvokeWithErrors tests corresponding registry method.
func TestRegistryInvokeWithErrors(t *testing.T) {
	source := NewEntrypoint(func() error {
		return errors.New("some function-specific error message")
	})

	registry := &registry{}
	equal(t, source.apply(registry), nil)

	err := registry.invokeEntrypoints()
	equal(t, err != nil, true)
	equal(t, normalizeSourceLines(fmt.Sprint(err)), ""+
		"some function-specific error message\n\n"+
		"Traceback:\n"+
		"  Entrypoint")
	equal(t, errors.Is(err, ErrEntrypointReturnedError), true)
}

// TestRegistryInvokeEntrypointWithFailedDependency tests that a failed dependency
// factory does not cause a nil-slice panic when the entrypoint returns an error.
func TestRegistryInvokeEntrypointWithFailedDependency(t *testing.T) {
	options := []Option{
		NewFactory(func() (string, error) {
			return "", errors.New("dependency factory error")
		}),
		NewEntrypoint(func(string) error { return nil }),
	}

	registry := &registry{}
	for _, option := range options {
		equal(t, option.apply(registry), nil)
	}

	err := registry.invokeEntrypoints()
	equal(t, err != nil, true)
	equal(t, errors.Is(err, ErrFactoryReturnedError), true)
	equal(t, normalizeSourceLines(fmt.Sprint(err)), ""+
		"dependency factory error\n\n"+
		"Traceback:\n"+
		"  Factory for string\n"+
		"  Entrypoint")
}

// TestRegistryInvokeMultipleEntrypointsWithFailedDependency tests that a failed
// dependency on one entrypoint does not abort invocation of the rest.
func TestRegistryInvokeMultipleEntrypointsWithFailedDependency(t *testing.T) {
	secondInvoked := false

	options := []Option{
		NewFactory(func() (string, error) {
			return "", errors.New("dependency factory error")
		}),
		NewEntrypoint(func(string) error { return nil }),
		NewEntrypoint(func() error {
			secondInvoked = true
			return errors.New("second entrypoint error")
		}),
	}

	registry := &registry{}
	for _, option := range options {
		equal(t, option.apply(registry), nil)
	}

	err := registry.invokeEntrypoints()
	equal(t, err != nil, true)
	equal(t, secondInvoked, true)
	equal(t, errors.Is(err, ErrFactoryReturnedError), true)
	equal(t, errors.Is(err, ErrEntrypointReturnedError), true)

	unwrap, ok := err.(interface{ Unwrap() []error })
	equal(t, ok, true)
	errs := unwrap.Unwrap()
	equal(t, len(errs), 2)
	equal(t, normalizeSourceLines(errs[0].Error()), ""+
		"dependency factory error\n\n"+
		"Traceback:\n"+
		"  Factory for string\n"+
		"  Entrypoint")
	equal(t, normalizeSourceLines(errs[1].Error()), ""+
		"second entrypoint error\n\n"+
		"Traceback:\n"+
		"  Entrypoint")
}

// TestIsEmptyInterface tests checking of argument to be empty interface.
func TestIsEmptyInterface(t *testing.T) {
	var t1 any
	var t2 interface{}
	var t3 struct{}
	var t4 string
	var t5 interface{ Close() error }

	equal(t, isEmptyInterface(reflect.TypeOf(&t1).Elem()), true)
	equal(t, isEmptyInterface(reflect.TypeOf(&t2).Elem()), true)
	equal(t, isEmptyInterface(reflect.TypeOf(&t3).Elem()), false)
	equal(t, isEmptyInterface(reflect.TypeOf(&t4).Elem()), false)
	equal(t, isEmptyInterface(reflect.TypeOf(&t5).Elem()), false)
}

// TestIsErrorInterface tests checking of argument to be error.
func TestIsErrorInterface(t *testing.T) {
	var t1 any
	var t2 interface{}
	var t3 struct{}
	var t4 string
	var t5 error

	equal(t, isErrorInterface(reflect.TypeOf(&t1).Elem()), false)
	equal(t, isErrorInterface(reflect.TypeOf(&t2).Elem()), false)
	equal(t, isErrorInterface(reflect.TypeOf(&t3).Elem()), false)
	equal(t, isErrorInterface(reflect.TypeOf(&t4).Elem()), false)
	equal(t, isErrorInterface(reflect.TypeOf(&t5).Elem()), true)
}

// runWithTimeout runs fn and fails the test when it does not return in time,
// so a deadlock is reported as a failure instead of hanging the whole suite.
func runWithTimeout(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock: Run did not return")
		return nil
	}
}

// TestRegistryDynamicSelfResolve tests that a factory resolving its own service through
// any form of the built-in resolver or invoker gets a circular dependency error instead
// of a deadlock, and that the factory is still spawned exactly once.
func TestRegistryDynamicSelfResolve(t *testing.T) {
	type serviceA struct{}

	tests := []struct {
		name    string
		factory func(report func(error)) any
	}{
		{
			name: "Resolver",
			factory: func(report func(error)) any {
				return func(r *Resolver) *serviceA {
					var a *serviceA
					report(r.Resolve(&a))
					return &serviceA{}
				}
			},
		},
		{
			name: "Invoker",
			factory: func(report func(error)) any {
				return func(i *Invoker) *serviceA {
					_, err := i.Invoke(func(*serviceA) {})
					report(err)
					return &serviceA{}
				}
			},
		},
		{
			name: "ResolverInterface",
			factory: func(report func(error)) any {
				return func(r interface{ Resolve(any) error }) *serviceA {
					var a *serviceA
					report(r.Resolve(&a))
					return &serviceA{}
				}
			},
		},
		{
			name: "InvokerInterface",
			factory: func(report func(error)) any {
				return func(i interface{ Invoke(any) ([]any, error) }) *serviceA {
					_, err := i.Invoke(func(*serviceA) {})
					report(err)
					return &serviceA{}
				}
			},
		},
		{
			name: "OptionalResolver",
			factory: func(report func(error)) any {
				return func(r Optional[*Resolver]) *serviceA {
					var a *serviceA
					report(r.Get().Resolve(&a))
					return &serviceA{}
				}
			},
		},
		{
			name: "MultipleResolver",
			factory: func(report func(error)) any {
				return func(rs Multiple[*Resolver]) *serviceA {
					var a *serviceA
					report(rs[0].Resolve(&a))
					return &serviceA{}
				}
			},
		},
		{
			name: "ResolverFromResolver",
			factory: func(report func(error)) any {
				return func(r *Resolver) *serviceA {
					var inner *Resolver
					if err := r.Resolve(&inner); err != nil {
						report(err)
						return &serviceA{}
					}
					var a *serviceA
					report(inner.Resolve(&a))
					return &serviceA{}
				}
			},
		},
		{
			name: "ResolverFromInvoker",
			factory: func(report func(error)) any {
				return func(i *Invoker) *serviceA {
					_, err := i.Invoke(func(inner *Resolver) {
						var a *serviceA
						report(inner.Resolve(&a))
					})
					if err != nil {
						report(err)
					}
					return &serviceA{}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reports atomic.Int32
			var resolveErr error
			factory := NewFactory(tt.factory(func(err error) {
				reports.Add(1)
				resolveErr = err
			}))

			err := runWithTimeout(t, func() error {
				return Run(factory, NewEntrypoint(func(*serviceA) {}))
			})
			equal(t, err, nil)
			equal(t, reports.Load(), int32(1))
			equal(t, errors.Is(resolveErr, ErrCircularDependency), true)
			equal(t, normalizeSourceLines(fmt.Sprint(resolveErr)), ""+
				"circular dependency\n\n"+
				"Traceback:\n"+
				"  Factory for *gontainer.serviceA")
		})
	}
}

// TestRegistryDynamicResolveIndependent tests that a factory resolving from its body a
// service that does not depend on it gets the instance spawned by the service factory.
func TestRegistryDynamicResolveIndependent(t *testing.T) {
	type serviceA struct{}
	// The field gives the type a non-zero size, so distinct instances never share an address.
	type serviceB struct{ value int }

	var spawned, resolved *serviceB
	var resolveErr error
	err := runWithTimeout(t, func() error {
		return Run(
			NewFactory(func(r *Resolver) *serviceA {
				resolveErr = r.Resolve(&resolved)
				return &serviceA{}
			}),
			NewFactory(func() *serviceB {
				spawned = &serviceB{}
				return spawned
			}),
			NewEntrypoint(func(*serviceA) {}),
		)
	})
	equal(t, err, nil)
	equal(t, resolveErr, nil)
	equal(t, resolved != nil, true)
	equal(t, resolved == spawned, true)
}

// TestRegistryDynamicEmbeddedResolver tests that a service embedding the built-in resolver
// is resolved as the instance its factory returned.
func TestRegistryDynamicEmbeddedResolver(t *testing.T) {
	type locator struct{ *Resolver }

	var spawned, resolved *locator
	err := runWithTimeout(t, func() error {
		return Run(
			NewFactory(func(r *Resolver) *locator {
				spawned = &locator{Resolver: r}
				return spawned
			}),
			NewEntrypoint(func(l *locator) {
				resolved = l
			}),
		)
	})
	equal(t, err, nil)
	equal(t, resolved != nil, true)
	equal(t, resolved == spawned, true)
}

// TestRegistryDynamicCycle tests that a cycle between two factories, closed while a factory
// body resolves a service, reports a circular dependency error instead of a deadlock.
func TestRegistryDynamicCycle(t *testing.T) {
	type serviceA struct{}
	type serviceB struct{}

	t.Run("ThroughSignature", func(t *testing.T) {
		var spawnedB atomic.Bool
		var errA error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r *Resolver) *serviceA {
					var b *serviceB
					errA = r.Resolve(&b)
					return &serviceA{}
				}),
				NewFactory(func(*serviceA) *serviceB {
					spawnedB.Store(true)
					return &serviceB{}
				}),
				NewEntrypoint(func(*serviceA) {}),
			)
		})
		equal(t, err, nil)
		equal(t, spawnedB.Load(), false)
		equal(t, errors.Is(errA, ErrCircularDependency), true)
		equal(t, normalizeSourceLines(fmt.Sprint(errA)), ""+
			"circular dependency\n\n"+
			"Traceback:\n"+
			"  Factory for *gontainer.serviceA\n"+
			"  Factory for *gontainer.serviceB")
	})

	t.Run("ThroughSignatureWithResolverInterface", func(t *testing.T) {
		var errA error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r interface{ Resolve(any) error }) *serviceA {
					var b *serviceB
					errA = r.Resolve(&b)
					return &serviceA{}
				}),
				NewFactory(func(*serviceA) *serviceB { return &serviceB{} }),
				NewEntrypoint(func(*serviceA) {}),
			)
		})
		equal(t, err, nil)
		equal(t, errors.Is(errA, ErrCircularDependency), true)
	})

	t.Run("ThroughBodies", func(t *testing.T) {
		var b *serviceB
		var errA, errB error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r *Resolver) *serviceA {
					errA = r.Resolve(&b)
					return &serviceA{}
				}),
				NewFactory(func(r *Resolver) *serviceB {
					var a *serviceA
					errB = r.Resolve(&a)
					return &serviceB{}
				}),
				NewEntrypoint(func(*serviceA) {}),
			)
		})
		equal(t, err, nil)

		// The cycle is reported to B, which closes it, so A still gets its service.
		equal(t, errA, nil)
		equal(t, b != nil, true)
		equal(t, errors.Is(errB, ErrCircularDependency), true)
		equal(t, normalizeSourceLines(fmt.Sprint(errB)), ""+
			"circular dependency\n\n"+
			"Traceback:\n"+
			"  Factory for *gontainer.serviceA")
	})
}

// TestRegistryDynamicResolveFromUnrelatedGoroutine tests that a goroutine unrelated to a
// factory waits for the factory being spawned and gets the same instance.
func TestRegistryDynamicResolveFromUnrelatedGoroutine(t *testing.T) {
	// The field gives the type a non-zero size, so distinct instances never share an address.
	type serviceA struct{ value int }

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var fromEntrypoint, fromGoroutine *serviceA
	var goroutineErr error

	err := runWithTimeout(t, func() error {
		return Run(
			NewFactory(func() *serviceA {
				// A second call must fail the calls check instead of panicking on a closed channel.
				if calls.Add(1) == 1 {
					close(started)
				}
				<-release
				return &serviceA{}
			}),
			NewEntrypoint(func(r *Resolver) error {
				done := make(chan struct{})
				go func() {
					defer close(done)
					<-started
					goroutineErr = r.Resolve(&fromGoroutine)
				}()
				go func() {
					<-started
					// Give the goroutine time to wait for the factory being spawned.
					time.Sleep(50 * time.Millisecond)
					close(release)
				}()
				err := r.Resolve(&fromEntrypoint)
				<-done
				return err
			}),
		)
	})
	equal(t, err, nil)
	equal(t, goroutineErr, nil)
	equal(t, fromGoroutine == fromEntrypoint, true)
	equal(t, calls.Load(), int32(1))
}

// TestRegistryDynamicResolveAfterFactoryReturned tests that a resolver kept by a factory
// behaves as an external resolver once the factory returned: it waits for a service that
// is still being spawned instead of reporting a circular dependency.
func TestRegistryDynamicResolveAfterFactoryReturned(t *testing.T) {
	type serviceA struct{}
	type serviceB struct{}

	var callsB atomic.Int32
	bStarted := make(chan struct{})
	resolved := make(chan struct{})
	var b *serviceB
	var resolveErr error

	err := runWithTimeout(t, func() error {
		return Run(
			NewFactory(func(r *Resolver) *serviceA {
				// The goroutine outlives the factory, because the factory of B
				// starts only after this one returns.
				go func() {
					defer close(resolved)
					<-bStarted
					resolveErr = r.Resolve(&b)
				}()
				return &serviceA{}
			}),
			NewFactory(func(*serviceA) *serviceB {
				// A second call must fail the calls check instead of panicking on a closed channel.
				if callsB.Add(1) == 1 {
					close(bStarted)
				}
				// Give the goroutine time to resolve B while this factory is still running.
				select {
				case <-resolved:
				case <-time.After(100 * time.Millisecond):
				}
				return &serviceB{}
			}),
			NewEntrypoint(func(*serviceB) { <-resolved }),
		)
	})
	equal(t, err, nil)
	equal(t, resolveErr, nil)
	equal(t, b != nil, true)
	equal(t, callsB.Load(), int32(1))
}

// TestRegistryDynamicResolveFromFactoryGoroutine tests a goroutine that a factory starts
// with its resolver. While the factory is running, resolving the factory itself or a
// service that depends on it reports a circular dependency. Once the factory returned,
// the resolver behaves as an external one.
func TestRegistryDynamicResolveFromFactoryGoroutine(t *testing.T) {
	// The field gives the type a non-zero size, so distinct instances never share an address.
	type serviceA struct{ value int }
	type serviceB struct{}

	t.Run("SelfWhileRunning", func(t *testing.T) {
		var goroutineErr error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r *Resolver) *serviceA {
					done := make(chan struct{})
					go func() {
						defer close(done)
						var a *serviceA
						goroutineErr = r.Resolve(&a)
					}()
					<-done
					return &serviceA{}
				}),
				NewEntrypoint(func(*serviceA) {}),
			)
		})
		equal(t, err, nil)
		equal(t, errors.Is(goroutineErr, ErrCircularDependency), true)
	})

	t.Run("SelfAfterReturn", func(t *testing.T) {
		returned := make(chan struct{})
		done := make(chan struct{})
		var resolved, spawned *serviceA
		var goroutineErr error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r *Resolver) *serviceA {
					go func() {
						defer close(done)
						<-returned
						goroutineErr = r.Resolve(&resolved)
					}()
					return &serviceA{}
				}),
				NewEntrypoint(func(a *serviceA) {
					spawned = a
					close(returned)
					<-done
				}),
			)
		})
		equal(t, err, nil)
		equal(t, goroutineErr, nil)
		equal(t, resolved == spawned, true)
	})

	t.Run("SpawningDependentWhileRunning", func(t *testing.T) {
		// B is already being spawned and waits for A as its dependency.
		var goroutineErr error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r *Resolver) *serviceA {
					done := make(chan struct{})
					go func() {
						defer close(done)
						var b *serviceB
						goroutineErr = r.Resolve(&b)
					}()
					<-done
					return &serviceA{}
				}),
				NewFactory(func(*serviceA) *serviceB { return &serviceB{} }),
				NewEntrypoint(func(*serviceB) {}),
			)
		})
		equal(t, err, nil)
		equal(t, errors.Is(goroutineErr, ErrCircularDependency), true)
	})

	t.Run("NewDependentWhileRunning", func(t *testing.T) {
		// B is not requested by anyone else, so the goroutine starts spawning it.
		var goroutineErr error
		err := runWithTimeout(t, func() error {
			return Run(
				NewFactory(func(r *Resolver) *serviceA {
					done := make(chan struct{})
					go func() {
						defer close(done)
						var b *serviceB
						goroutineErr = r.Resolve(&b)
					}()
					<-done
					return &serviceA{}
				}),
				NewFactory(func(*serviceA) *serviceB { return &serviceB{} }),
				NewEntrypoint(func(*serviceA) {}),
			)
		})
		equal(t, err, nil)
		equal(t, errors.Is(goroutineErr, ErrCircularDependency), true)
	})
}

// TestRegistryDynamicResolveByKeptResolver tests that a resolver kept by a returned factory
// reports a cycle, instead of blocking, when another factory uses it to resolve itself.
func TestRegistryDynamicResolveByKeptResolver(t *testing.T) {
	type holder struct{ resolver *Resolver }
	type target struct{}

	done := make(chan error, 1)
	go func() {
		done <- Run(
			NewFactory(func(r *Resolver) *holder { return &holder{resolver: r} }),
			NewFactory(func(h *holder) (*target, error) {
				var self *target
				return &target{}, h.resolver.Resolve(&self)
			}),
			NewEntrypoint(func(*target) {}),
		)
	}()

	select {
	case err := <-done:
		if !errors.Is(err, ErrCircularDependency) {
			t.Fatalf("want circular dependency error, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("factory resolving itself through a kept resolver blocked")
	}
}
