class MutexLockGuard {
 public:
  explicit MutexLockGuard(MutexLock& mutex) ACQUIRE(mutex) : mutex_(mutex) {}
};
#define MutexLockGuard(x) error "guard macro"
