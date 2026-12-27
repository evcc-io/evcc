package server

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/gorilla/mux"
)

// paramDefaultTTL avoids reading the device on each form change
const paramDefaultTTL = time.Minute

var (
	paramDefaultMu    sync.Mutex
	paramDefaultCache = make(map[string]func() (float64, error))
)

// paramDefaultHandler reads the plugin default of a template param using the form values.
// The plugin config is taken from the template only, never from the request.
func paramDefaultHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)

	class, err := templates.ClassString(vars["class"])
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	req, err := decodeDeviceConfig(r.Body, class)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	tmpl, err := templateForConfig(class, req.Other)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	p, conf, err := templates.RenderDefault(class, vars["param"], filterValidTemplateParams(&tmpl, req.Other))
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// values must not turn the default into a script
	if valueHasCriticalSource(class, conf) {
		jsonError(w, http.StatusBadRequest, errors.New("source not allowed"))
		return
	}

	get, err := paramDefaultGetter(conf)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	val, err := get()
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	scale := 100.0 // hide conversion noise
	if p.Type == templates.TypeInt {
		scale = 1
	}

	// same format as service values
	jsonWrite(w, []string{strconv.FormatFloat(math.Round(val*scale)/scale, 'f', -1, 64)})
}

// paramDefaultGetter shares the getter of identical configs. Failed reads are not cached.
func paramDefaultGetter(conf map[string]any) (func() (float64, error), error) {
	key, err := json.Marshal(conf)
	if err != nil {
		return nil, err
	}

	paramDefaultMu.Lock()
	get, ok := paramDefaultCache[string(key)]
	paramDefaultMu.Unlock()
	if ok {
		return get, nil
	}

	var cc plugin.Config
	if err := util.DecodeOther(conf, &cc); err != nil {
		return nil, err
	}

	// not tied to the request, connections are shared
	get, err = cc.FloatGetter(context.Background())
	if err != nil {
		return nil, err
	}

	paramDefaultMu.Lock()
	defer paramDefaultMu.Unlock()

	// the fallback source reads once
	paramDefaultCache[string(key)] = get
	time.AfterFunc(paramDefaultTTL, func() {
		paramDefaultMu.Lock()
		defer paramDefaultMu.Unlock()
		delete(paramDefaultCache, string(key))
	})

	return get, nil
}
