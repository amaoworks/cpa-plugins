package main

/*
#include <stdint.h>
#include <stdlib.h>

// CLIProxyAPI native plugin C ABI, version 1.
typedef struct {
    void* ptr;
    size_t len;
} cliproxy_buffer;

typedef int (*host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*host_free_fn)(void*, size_t);

typedef struct {
    uint32_t abi_version;
    void* host_ctx;
    host_call_fn call;
    host_free_fn free_buffer;
} cliproxy_host_api;

typedef struct {
    uint32_t abi_version;
    int (*call)(char*, uint8_t*, size_t, cliproxy_buffer*);
    void (*free_buffer)(void*, size_t);
    void (*shutdown)(void);
} cliproxy_plugin_api;

extern int voyagePluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void voyagePluginFree(void*, size_t);
extern void voyagePluginShutdown(void);

static cliproxy_host_api cpa_host;

static int initialize(const cliproxy_host_api* host, cliproxy_plugin_api* plugin) {
    if (!host || !plugin || host->abi_version != 1 || !host->call || !host->free_buffer) {
        return 1;
    }
    cpa_host = *host;
    plugin->abi_version = 1;
    plugin->call = voyagePluginCall;
    plugin->free_buffer = voyagePluginFree;
    plugin->shutdown = voyagePluginShutdown;
    return 0;
}

static int call_host(const char* method, const uint8_t* request, size_t length, cliproxy_buffer* response) {
    return cpa_host.call(cpa_host.host_ctx, method, request, length, response);
}

static void free_host_buffer(void* ptr, size_t length) {
    cpa_host.free_buffer(ptr, length);
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"math"
	"unsafe"
)

var plugin voyagePlugin

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	return C.initialize(host, plugin)
}

//export voyagePluginCall
func voyagePluginCall(method *C.char, request *C.uint8_t, length C.size_t, response *C.cliproxy_buffer) C.int {
	if response == nil {
		return 1
	}
	*response = C.cliproxy_buffer{}
	if method == nil || length > math.MaxInt32 || (length > 0 && request == nil) {
		return 1
	}
	var body []byte
	if length > 0 {
		body = C.GoBytes(unsafe.Pointer(request), C.int(length))
	}
	out, err := json.Marshal(plugin.dispatch(C.GoString(method), body, hostHTTP))
	if err != nil {
		return 1
	}
	response.ptr = C.CBytes(out)
	response.len = C.size_t(len(out))
	return 0
}

//export voyagePluginFree
func voyagePluginFree(ptr unsafe.Pointer, _ C.size_t) {
	C.free(ptr)
}

//export voyagePluginShutdown
func voyagePluginShutdown() {}

func hostHTTP(req httpRequest) (httpResponse, error) {
	data, err := json.Marshal(req)
	if err != nil {
		return httpResponse{}, err
	}
	method := C.CString("host.http.do")
	defer C.free(unsafe.Pointer(method))
	payload := C.CBytes(data)
	defer C.free(payload)
	var buffer C.cliproxy_buffer
	code := C.call_host(method, (*C.uint8_t)(payload), C.size_t(len(data)), &buffer)
	if buffer.ptr != nil {
		defer C.free_host_buffer(buffer.ptr, buffer.len)
	}
	if code != 0 || buffer.ptr == nil || buffer.len == 0 || buffer.len > math.MaxInt32 {
		return httpResponse{}, errors.New("host HTTP callback failed")
	}
	var result struct {
		OK     bool
		Result httpResponse
	}
	if err := json.Unmarshal(C.GoBytes(buffer.ptr, C.int(buffer.len)), &result); err != nil {
		return httpResponse{}, err
	}
	if !result.OK {
		return httpResponse{}, errors.New("host HTTP request failed")
	}
	return result.Result, nil
}
