#include "oolu.h"

using namespace olu;

const int Buf::kSize = 4;

struct Buf::Inner {
    int v;
};

int Buf::get() { return kSize; }
