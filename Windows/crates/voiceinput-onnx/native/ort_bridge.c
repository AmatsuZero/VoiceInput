#include "onnxruntime_c_api.h"
#include <limits.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
typedef HMODULE Module;
#else
#include <dlfcn.h>
typedef void* Module;
#endif

typedef const OrtApiBase*(ORT_API_CALL* GetApiBase)(void);

typedef struct {
    Module module;
    const OrtApi* api;
    OrtEnv* env;
    OrtSession* session;
    OrtMemoryInfo* memory;
} Session;

static void ORT_API_CALL silent_log(void* context, OrtLoggingLevel level, const char* category,
                                    const char* log_id, const char* location, const char* message) {
    (void)context;
    (void)level;
    (void)category;
    (void)log_id;
    (void)location;
    (void)message;
}

static int status_ok(const Session* session, OrtStatus* status) {
    if (status == NULL)
        return 1;
    session->api->ReleaseStatus(status);
    return 0;
}

void vi_ort_close(Session* session) {
    if (session == NULL)
        return;
    if (session->memory != NULL)
        session->api->ReleaseMemoryInfo(session->memory);
    if (session->session != NULL)
        session->api->ReleaseSession(session->session);
    if (session->env != NULL)
        session->api->ReleaseEnv(session->env);
    if (session->module != NULL) {
#ifdef _WIN32
        FreeLibrary(session->module);
#else
        dlclose(session->module);
#endif
    }
    free(session);
}

Session* vi_ort_open(const ORTCHAR_T* runtime_path, const ORTCHAR_T* model_path) {
    Session* session = calloc(1, sizeof(*session));
    if (session == NULL)
        return NULL;

    GetApiBase get_api_base = NULL;
#ifdef _WIN32
    session->module = LoadLibraryExW(runtime_path, NULL, LOAD_LIBRARY_SEARCH_SYSTEM32);
    if (session->module != NULL)
        get_api_base = (GetApiBase)GetProcAddress(session->module, "OrtGetApiBase");
#else
    session->module = dlopen(runtime_path, RTLD_LOCAL | RTLD_NOW);
    if (session->module != NULL)
        get_api_base = (GetApiBase)dlsym(session->module, "OrtGetApiBase");
#endif
    if (get_api_base == NULL) {
        vi_ort_close(session);
        return NULL;
    }
    session->api = get_api_base()->GetApi(ORT_API_VERSION);
    if (session->api == NULL) {
        vi_ort_close(session);
        return NULL;
    }

    const OrtApi* api = session->api;
    OrtSessionOptions* options = NULL;
    int opened =
        status_ok(session, api->CreateEnvWithCustomLogger(silent_log, NULL, ORT_LOGGING_LEVEL_FATAL,
                                                          "VoiceInput", &session->env)) &&
        status_ok(session, api->CreateSessionOptions(&options)) &&
        status_ok(session, api->SetIntraOpNumThreads(options, 2)) &&
        status_ok(session,
                  api->CreateSession(session->env, model_path, options, &session->session)) &&
        status_ok(session,
                  api->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &session->memory));
    if (options != NULL)
        api->ReleaseSessionOptions(options);
    if (!opened) {
        vi_ort_close(session);
        return NULL;
    }
    return session;
}

int vi_ort_metadata(Session* session, const char* key, char* output, size_t capacity) {
    const OrtApi* api = session->api;
    OrtModelMetadata* metadata = NULL;
    OrtAllocator* allocator = NULL;
    char* value = NULL;
    int found = 0;
    if (status_ok(session, api->GetAllocatorWithDefaultOptions(&allocator)) &&
        status_ok(session, api->SessionGetModelMetadata(session->session, &metadata)) &&
        status_ok(session,
                  api->ModelMetadataLookupCustomMetadataMap(metadata, allocator, key, &value)) &&
        value != NULL) {
        size_t size = strlen(value) + 1;
        if (size <= capacity) {
            memcpy(output, value, size);
            found = 1;
        }
    }
    if (value != NULL)
        allocator->Free(allocator, value);
    if (metadata != NULL)
        api->ReleaseModelMetadata(metadata);
    return found;
}

int32_t vi_ort_run(Session* session, float* features, int32_t frames, int32_t dimension,
                   int32_t language, int32_t text_norm, int32_t vocab, int32_t* ids,
                   size_t ids_capacity) {
    if (frames <= 0 || frames > INT32_MAX - 4 || dimension <= 0 || vocab <= 0 ||
        (size_t)(frames + 4) > ids_capacity ||
        (size_t)frames > SIZE_MAX / (size_t)dimension / sizeof(float) ||
        (size_t)(frames + 4) > SIZE_MAX / (size_t)vocab / sizeof(float))
        return -1;

    const OrtApi* api = session->api;
    const char* input_names[] = {"x", "x_length", "language", "text_norm"};
    const char* output_names[] = {"logits"};
    OrtValue* inputs[4] = {NULL, NULL, NULL, NULL};
    OrtValue* output = NULL;
    OrtTensorTypeAndShapeInfo* info = NULL;
    int64_t shape[] = {1, frames, dimension};
    int64_t scalar_shape = 1;
    int32_t scalars[] = {frames, language, text_norm};
    int32_t result = -1;
    if (!status_ok(session, api->CreateTensorWithDataAsOrtValue(
                                session->memory, features,
                                (size_t)frames * (size_t)dimension * sizeof(float), shape, 3,
                                ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &inputs[0])))
        goto cleanup;

    for (int i = 0; i < 3; i++) {
        if (!status_ok(session, api->CreateTensorWithDataAsOrtValue(
                                    session->memory, &scalars[i], sizeof(int32_t), &scalar_shape, 1,
                                    ONNX_TENSOR_ELEMENT_DATA_TYPE_INT32, &inputs[i + 1])))
            goto cleanup;
    }

    size_t dimensions = 0;
    int64_t output_shape[3];
    ONNXTensorElementDataType type;
    void* data = NULL;
    const OrtValue* input_values[] = {inputs[0], inputs[1], inputs[2], inputs[3]};
    if (!status_ok(session, api->Run(session->session, NULL, input_names, input_values, 4,
                                     output_names, 1, &output)) ||
        !status_ok(session, api->GetTensorTypeAndShape(output, &info)) ||
        !status_ok(session, api->GetTensorElementType(info, &type)) ||
        type != ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT ||
        !status_ok(session, api->GetDimensionsCount(info, &dimensions)) || dimensions != 3 ||
        !status_ok(session, api->GetDimensions(info, output_shape, 3)) || output_shape[0] != 1 ||
        output_shape[1] != (int64_t)frames + 4 || output_shape[2] != vocab ||
        !status_ok(session, api->GetTensorMutableData(output, &data)) || data == NULL)
        goto cleanup;

    const float* row = data;
    for (int32_t i = 0; i < frames + 4; i++, row += vocab) {
        int32_t best = 0;
        if (!isfinite(row[0]))
            goto cleanup;
        for (int32_t j = 1; j < vocab; j++) {
            if (!isfinite(row[j]))
                goto cleanup;
            if (row[j] > row[best])
                best = j;
        }
        ids[i] = best;
    }
    result = frames + 4;

cleanup:
    if (info != NULL)
        api->ReleaseTensorTypeAndShapeInfo(info);
    if (output != NULL)
        api->ReleaseValue(output);
    for (int i = 0; i < 4; i++) {
        if (inputs[i] != NULL)
            api->ReleaseValue(inputs[i]);
    }
    return result;
}
