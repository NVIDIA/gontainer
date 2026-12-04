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
	"bytes"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
)

// registry contains all defined factories.
type registry struct {
	factories   []*factory
	sequence    []*factory
	entrypoints []*factory
	mutex       sync.Mutex
}

// registerFactory registers factory function in the registry.
func (r *registry) registerFactory(fact *factory) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.factories = append(r.factories, fact)
}

// registerEntrypoint registers entrypoint function in the registry.
func (r *registry) registerEntrypoint(fact *factory) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.entrypoints = append(r.entrypoints, fact)
}

// validateRegistry validates all registered state.
// Validate checks for availability of all non-optional types
// and for possible circular dependencies between factories.
func (r *registry) validateRegistry() error {
	// Prepare result errors accumulator.
	var errs errorGroup

	// Combine all factories and functions for validation.
	allFactories := make([]*factory, 0, len(r.factories)+len(r.entrypoints))
	allFactories = append(allFactories, r.factories...)
	allFactories = append(allFactories, r.entrypoints...)

	// Validate all input types are resolvable.
	for _, fact := range allFactories {
		for _, inType := range fact.inTypes {
			// Is this type wrapped to the `Optional[type]`?
			_, isOptional := isOptionalType(inType)
			if isOptional {
				continue
			}

			// Is this type wrapped to the `Multiple[type]`?
			_, isMultiple := isMultipleType(inType)
			if isMultiple {
				continue
			}

			// Could a factory for this type be resolved?
			foundFactories := r.findFactories(inType, false)
			if len(foundFactories) == 0 {
				errs = append(errs, newDependencyNotResolvedError(fact, inType))
				continue
			}
		}
	}

	// Validate all output types are unique.
	for _, fact := range r.factories {
		// Prepare factory output type.
		outType := fact.getOutType()

		// Skip factories without output type.
		if outType == nil {
			continue
		}

		// Validate uniqueness of the factory output type.
		factories := r.findFactories(outType, true)
		if len(factories) > 1 {
			errs = append(errs, newFactoryTypeDuplicatedError(fact))
		}
	}

	// Validate for circular dependencies.
	for _, fact := range r.factories {
		factories := []*factory{fact}
		visited := make(map[*factory]bool)
	iteration:
		for len(factories) > 0 {
			nextFact := factories[0]
			factories = factories[1:]

			if visited[nextFact] {
				continue
			}
			visited[nextFact] = true

			for _, inType := range nextFact.inTypes {
				// Is this type wrapped to the `Optional[type]`?
				innerType, isOptional := isOptionalType(inType)
				if isOptional {
					inType = innerType
				}

				// Is this type wrapped to the `Multiple[type]`?
				innerType, isMultiple := isMultipleType(inType)
				if isMultiple {
					inType = innerType
				}

				// Walk through the factories this in argument resolves to.
				typeFactories := r.findFactories(inType, isMultiple)
				for _, factoryForType := range typeFactories {
					if factoryForType == fact {
						errs = append(errs, newCircularDependencyError(fact))
						break iteration
					}
				}

				factories = append(factories, typeFactories...)
			}
		}
	}

	// Validate for entrypoints count.
	if len(r.entrypoints) == 0 {
		errs = append(errs, ErrNoEntrypointsProvided)
	}

	// Return nil if no errors found.
	if len(errs) == 0 {
		return nil
	}

	// Return collected errors.
	return errs
}

// invokeEntrypoints invokes registered entrypoints.
func (r *registry) invokeEntrypoints() error {
	// Prepare result errors accumulator.
	var errs errorGroup

	// Invoke all functions in the registry.
	for _, fact := range r.entrypoints {
		// Invoke the factory.
		if err := r.invokeFactory(fact, nil); err != nil {
			errs = append(errs, newFactoryResolveFailedError(fact, err))

			// The entrypoint was not invoked.
			continue
		}

		// Handle factory error.
		if err := fact.getOutError(); err != nil {
			errs = append(errs, newEntrypointReturnedErrorError(fact, err))
		}
	}

	// Return nil if no errors found.
	if len(errs) == 0 {
		return nil
	}

	// Return collected errors.
	return errs
}

// closeFactories closes all factories in the reverse order.
func (r *registry) closeFactories() error {
	// Prepare result errors accumulator.
	var errs errorGroup

	// Close all spawned factories in the reverse order.
	for index := len(r.sequence) - 1; index >= 0; index-- {
		fact := r.sequence[index]

		// Invoke close callback function.
		if err := fact.getOutClose()(); err != nil {
			errs = append(errs, newFactoryCloseFailedError(fact, err))
		}
	}

	// Return nil if no errors found.
	if len(errs) == 0 {
		return nil
	}

	// Return collected errors.
	return errs
}

// resolveService resolves and returns the service based on the type.
func (r *registry) resolveService(serviceType reflect.Type, chain []*factory) (reflect.Value, error) {
	// Is a target type - optional container?
	innerType, isOptional := isOptionalType(serviceType)
	if isOptional {
		return r.resolveOptional(serviceType, innerType, chain)
	}

	// Is a target type - multiple container?
	innerType, isMultiple := isMultipleType(serviceType)
	if isMultiple {
		return r.resolveMultiple(serviceType, innerType, chain)
	}

	// Resolve regular service.
	return r.resolveRegular(serviceType, chain)
}

// resolveOptional resolves a service wrapped with an optional type.
func (r *registry) resolveOptional(optionalType, serviceType reflect.Type, chain []*factory) (reflect.Value, error) {
	// Resolve the first matching service by a specified type.
	serviceValues, err := r.resolveByType(serviceType, false, chain)
	if err != nil {
		return reflect.Value{}, err
	}

	// Resolve of regular types leads to an error if the factory for the type is not registered
	// in the container. Resolve of optional types works differently: if the optional type is
	// not found, then a zero-value box should be returned instead. For example, resolving an
	// unregistered type `Config` triggers an error, while resolving `gontainer.Optional[Config]`
	// returns a zero-value box.
	if len(serviceValues) == 0 {
		return newOptionalZero(optionalType), nil
	}

	// Return resolved service in an optional box type.
	// For example, if a factory accepts `gontainer.Optional[Config]`,
	// then it is required to wrap the `Config` with an `Optional` struct.
	return newOptionalValue(optionalType, serviceValues[0]), nil
}

// resolveMultiple resolves all services fits to the multiple type.
func (r *registry) resolveMultiple(multipleType, serviceType reflect.Type, chain []*factory) (reflect.Value, error) {
	// Resolve all matching services by a specified type.
	serviceValues, err := r.resolveByType(serviceType, true, chain)
	if err != nil {
		return reflect.Value{}, err
	}

	// Return resolved services in a multiple box type.
	return newMultipleValue(multipleType, serviceValues), nil
}

// resolveRegular resolves a regular (non-optional, non-multiple) service.
func (r *registry) resolveRegular(serviceType reflect.Type, chain []*factory) (reflect.Value, error) {
	// Resolve the first matching service by a specified type.
	resolvedValues, err := r.resolveByType(serviceType, false, chain)
	if err != nil {
		return reflect.Value{}, err
	}

	// Resolve of regular types leads to an error if the factory for the type is not registered
	// in the container. Resolve of optional types works differently: if the optional type is
	// not found, then a zero-value box should be returned instead. For example, resolving an
	// unregistered type `Config` triggers an error, while resolving `gontainer.Optional[Config]`
	// returns a zero-value box.
	if len(resolvedValues) == 0 {
		return reflect.Value{}, newDependencyNotResolvedError(nil, serviceType)
	}

	// Pick first found service value.
	return resolvedValues[0], nil
}

// resolveByType resolves the services that fit the specified type. When all is
// false, only the first matching factory is spawned and returned, which is what
// regular and optional resolution need; when all is true, every matching factory
// is spawned, which is what Multiple resolution needs. This matters for interface
// types with several implementations: a regular or optional dependency must not
// instantiate the implementations it does not return.
func (r *registry) resolveByType(serviceType reflect.Type, all bool, chain []*factory) ([]reflect.Value, error) {
	// Lookup factory definitions to spawn by an output type.
	factories := r.findFactories(serviceType, all)

	// Prepare result values slice.
	results := make([]reflect.Value, 0, len(factories))

	// Spawn the selected factories.
	for _, fact := range factories {
		// Handle found factory definition.
		if err := r.spawnFactory(fact, chain); err != nil {
			return nil, newFactoryResolveFailedError(fact, err)
		}

		// Handle error returned by the factory.
		if err := fact.getOutError(); err != nil {
			return nil, newFactoryReturnedErrorError(fact, err)
		}

		// Get the factory result output.
		value := fact.getOutValue()

		// Replace a service output value for the chain.
		if service, ok := value.Interface().(interface {
			replaceOutValue(value reflect.Value, chain []*factory) reflect.Value
		}); ok {
			value = service.replaceOutValue(value, chain)
		}

		// Handle the factory result output.
		results = append(results, value)
	}

	// Return resolved values.
	return results, nil
}

// findFactories lookups for factories for an output type in the registry. It returns
// every matching factory in registration order when all is set, and only the first
// one otherwise.
func (r *registry) findFactories(serviceType reflect.Type, all bool) []*factory {
	// Prepare result factories slice.
	var factories []*factory

	// Lookup for factories in the registry.
	for _, fact := range r.factories {
		outType := fact.getOutType()

		// Skip factories without an output type.
		if outType == nil {
			continue
		}

		// Desired service type matched.
		if outType == serviceType {
			factories = append(factories, fact)
			continue
		}

		// Desired service type implements an interface.
		if serviceType.Kind() == reflect.Interface {
			if outType.Implements(serviceType) {
				factories = append(factories, fact)
				continue
			}
		}
	}

	// Keep only the first matching factory unless all of them are requested.
	if !all && len(factories) > 1 {
		factories = factories[:1]
	}

	// Return matched factories.
	return factories
}

// spawnFactory instantiates specified factory definition.
func (r *registry) spawnFactory(fact *factory, chain []*factory) error {
	// Check factory already spawned.
	// A spawned factory is never a cycle, even if it is still in the chain.
	if fact.getIsSpawned() {
		return nil
	}

	// Check factory is being spawned in the same chain.
	// The chain already holds the factory lock, so this check must precede it.
	if isActiveChain(chain) && slices.Contains(chain, fact) {
		return newCircularDependencyError(nil)
	}

	// Lock the factory spawn mutex.
	// When the mutex is held by this very goroutine, the factory is being spawned
	// up the call stack, e.g. through a resolver kept past its own factory.
	if !fact.spawnMu.TryLock() {
		if fact.spawnOwner.Load() == goroutineID() {
			return newCircularDependencyError(nil)
		}
		fact.spawnMu.Lock()
	}
	fact.spawnOwner.Store(goroutineID())
	defer func() {
		fact.spawnOwner.Store(0)
		fact.spawnMu.Unlock()
	}()

	// Check again factory already spawned.
	// Another goroutine may have spawned it while this one waited for the lock.
	if fact.getIsSpawned() {
		return nil
	}

	// Invoke the factory.
	err := r.invokeFactory(fact, chain)
	if err != nil {
		return err
	}

	// Save the factory spawn status.
	fact.setIsSpawned(true)

	// Save the factory spawn order.
	r.mutex.Lock()
	r.sequence = append(r.sequence, fact)
	r.mutex.Unlock()

	// Factory spawned successfully.
	return nil
}

// invokeFactory calls the factory function and saves output values.
func (r *registry) invokeFactory(fact *factory, chain []*factory) error {
	// Extend the chain with the factory, copying it because the chain is shared.
	chain = append(slices.Clone(getActiveChain(chain)), fact)

	// Get or spawn factory input values recursively.
	inValues := make([]reflect.Value, 0, len(fact.inTypes))
	for _, inType := range fact.inTypes {
		// Resolve factory input dependency.
		inValue, err := r.resolveService(inType, chain)
		if err != nil {
			return err
		}

		// Append resolved input value.
		inValues = append(inValues, inValue)
	}

	// Call the factory using input arguments.
	outValues := fact.funcValue.Call(inValues)

	// Set factory output values.
	fact.setOutValues(outValues)

	// Factory invoked successfully.
	return nil
}

// isActiveChain reports whether the last factory of the chain is still being spawned. The
// last factory owns the chain and is marked spawned once its function returns, after which
// a resolver or invoker keeping the chain no longer runs inside any factory of it.
func isActiveChain(chain []*factory) bool {
	return len(chain) > 0 && !chain[len(chain)-1].getIsSpawned()
}

// getActiveChain returns the chain if it is active, and no chain otherwise.
func getActiveChain(chain []*factory) []*factory {
	if !isActiveChain(chain) {
		return nil
	}
	return chain
}

// isEmptyInterface returns true when argument is an `any` interface.
func isEmptyInterface(typ reflect.Type) bool {
	return typ.Kind() == reflect.Interface && typ.NumMethod() == 0
}

// isErrorInterface returns true when argument is an error interface.
func isErrorInterface(typ reflect.Type) bool {
	errType := reflect.TypeOf((*error)(nil)).Elem()
	return typ.Kind() == reflect.Interface && typ.Implements(errType)
}

// isCloseCallback returns true when argument is a close callback function.
func isCloseCallback(typ reflect.Type) bool {
	refType := reflect.TypeOf(func() error { return nil })
	return typ.Kind() == reflect.Func && typ == refType
}

// goroutineID returns the id of the calling goroutine. It is only used on the slow path,
// where the spawn mutex is contended or just acquired, to tell a call made by the goroutine
// that already spawns a factory from a call made by another one.
func goroutineID() uint64 {
	var buf [64]byte
	// The header looks like "goroutine 123 [running]:".
	header := bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine "))
	id, _ := strconv.ParseUint(string(header[:bytes.IndexByte(header, ' ')]), 10, 64)
	return id
}
