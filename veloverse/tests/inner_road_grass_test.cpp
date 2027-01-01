#include "InnerRoadGrass.h"
#include <cassert>
#include <climits>

int main()
{
	using namespace Veloverse::InnerRoadGrass;
	assert(!ValidRange(-1, 2, 10));
	assert(!ValidRange(INT_MIN, 2, 10));
	assert(!ValidRange(0, INT_MIN, 10));
	assert(!ValidRange(0, -1, 10));
	assert(!ValidRange(0, 0, 10));
	assert(!ValidRange(0, 1, 10));
	assert(!ValidRange(9, 2, 10));
	assert(!ValidRange(11, 2, 10));
	assert(!ValidRange(INT_MAX, 2, INT_MAX));
	assert(!ValidRange(1, INT_MAX, INT_MAX));
	assert(ValidRange(0, 2, 2));
	assert(ValidRange(8, 2, 10));
	assert(ValidRange(0, INT_MAX, INT_MAX));
	assert(ValidRange(INT_MAX - 8, 8, INT_MAX));
	const int Last = INT_MAX - 1;
	const int Next = BayEnd(INT_MAX - 8, Last);
	assert(Next == INT_MAX - 3);
	assert(BayEnd(Next, Last) == Last);
	assert(BayEnd(3, 8) == 8);
	assert(BayEnd(8, 9) == 9);
}
