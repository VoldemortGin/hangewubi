/* 打印 include/hangewubi.h 中结构体 / 枚举的 ABI 布局；与 go/cabi 的 TestLayout 输出逐字节比对。 */
#include <stddef.h>
#include <stdio.h>

#include "hangewubi.h"

#define SIZE(T) printf("sizeof %s %zu align %zu\n", #T, sizeof(T), _Alignof(T))
#define OFF(T, F) printf("offsetof %s.%s %zu size %zu\n", #T, #F, offsetof(T, F), sizeof(((T *)0)->F))
#define ENUMV(V) printf("enum %s %d\n", #V, (int)(V))

int main(void) {
    SIZE(FfiAction);
    ENUMV(FFI_ACTION_COMMIT);
    ENUMV(FFI_ACTION_UPDATE_CANDIDATES);
    ENUMV(FFI_ACTION_RESET);
    ENUMV(FFI_ACTION_UNHANDLED);
    SIZE(FfiResult);
    OFF(FfiResult, action);
    OFF(FfiResult, text);
    SIZE(FfiCandidate);
    OFF(FfiCandidate, text);
    OFF(FfiCandidate, code);
    OFF(FfiCandidate, is_user);
    SIZE(FfiCandidateList);
    OFF(FfiCandidateList, candidates);
    OFF(FfiCandidateList, count);
    return 0;
}
