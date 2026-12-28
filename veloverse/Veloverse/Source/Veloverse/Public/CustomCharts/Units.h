// Plain labels for chart numeric units; no locale or renderer dependency.
#pragma once

#include "CustomCharts/Evaluate.h"

namespace Veloverse::Charts
{
inline std::string FormatUnit(double Value, std::string_view Unit, EScale Scale = EScale::Linear,
                              bool Imperial = false)
{
	if (Missing(Number(Value))) return "—";
	const auto Two = [](unsigned N) { return (N < 10 ? "0" : "") + std::to_string(N); };
	constexpr std::string_view Days[] = {"Mon","Tue","Wed","Thu","Fri","Sat","Sun"};
	constexpr std::string_view Months[] = {"Jan","Feb","Mar","Apr","May","Jun","Jul","Aug","Sep","Oct","Nov","Dec"};
	if (Unit == "weekday")
		return Value >= 0 && Value <= 6 && Whole(Value) ? std::string(Days[static_cast<int>(Value)]) : "—";
	if (Unit == "clock-hour")
		return Value >= 0 && Value <= 24 && Whole(Value) ? Two(static_cast<unsigned>(Value)) + ":00" : "—";
	if (Unit == "month" && Scale != EScale::Time)
		return Value >= 1 && Value <= 12 && Whole(Value) ? std::string(Months[static_cast<int>(Value) - 1]) : "—";
	if (Unit == "ride-date") return FormatUnit(std::floor(Value / 86400.),"day",EScale::Time);
	if (Unit == "day" || Unit == "month")
	{
		if (!Detail::CivilDay(Value)) return "—";
		const std::chrono::year_month_day Date{
		    std::chrono::sys_days{std::chrono::days{static_cast<int>(Value)}}};
		const auto Year = std::to_string(static_cast<int>(Date.year()));
		const auto Month = static_cast<unsigned>(Date.month());
		if (Unit == "month") return std::string(Months[Month - 1]) + " " + Year;
		return std::string(4 - Year.size(), '0') + Year + "-" + Two(Month) + "-" +
		       Two(static_cast<unsigned>(Date.day()));
	}
	if (Unit == "s" && std::abs(Value) < 1e15)
	{
		const auto Seconds = static_cast<unsigned long long>(std::floor(std::abs(Value)));
		const std::string Sign = Value < 0 && Seconds != 0 ? "−" : "";
		const auto Hours=Seconds/3600, Minutes=Seconds/60%60, Tail=Seconds%60;
		if (Hours) return Sign + std::to_string(Hours) + (Minutes ? " h " + std::to_string(Minutes) + " min" : " h");
		if (Minutes) return Sign + std::to_string(Minutes) + " min" + (Tail ? " " + std::to_string(Tail) + " s" : "");
		return Sign + std::to_string(Tail) + " s";
	}
	std::string_view Suffix = Unit;
	if (Unit == "raw") Suffix = {};
	else if (Unit == "rides") Suffix = Value == 1 ? "ride" : "rides";
	else if (Unit == "distance") { Value /= Imperial ? 1609.344 : 1000.0; Suffix = Imperial ? "mi" : "km"; }
	else if (Unit == "height") { if (Imperial) Value *= 3.28084; Suffix = Imperial ? "ft" : "m"; }
	else if (Unit == "mass") { if (Imperial) Value *= 2.20462; Suffix = Imperial ? "lb" : "kg"; }
	else if (Unit == "speed") { Value *= Imperial ? 3600.0 / 1609.344 : 3.6; Suffix = Imperial ? "mph" : "km/h"; }
	char Buffer[32];
	const auto Result = Unit == "W/kg" && std::abs(Value) < 1e20 ?
	    std::to_chars(Buffer, Buffer + sizeof(Buffer), Value, std::chars_format::fixed, 2) :
	    std::to_chars(Buffer, Buffer + sizeof(Buffer), Value, std::chars_format::general, 6);
	if (Result.ec != std::errc{}) return "—";
	auto Out = std::string(Buffer, Result.ptr);
	if (!Suffix.empty()) { Out += ' '; Out += Suffix; }
	return Out;
}
inline int ChartYear(double Day)
{
	if (!Detail::CivilDay(Day)) return 0;
	const std::chrono::year_month_day Date{std::chrono::sys_days{std::chrono::days{static_cast<int>(Day)}}};
	return static_cast<int>(Date.year());
}

inline std::string ChartDate(double Day, bool MonthOnly, bool ShowYear)
{
	const auto Month = FormatUnit(Day,"month",EScale::Time);
	if (Month == "—") return Month;
	const auto Iso = FormatUnit(Day,"day",EScale::Time);
	return (MonthOnly ? std::string{} : (Iso[8]=='0' ? Iso.substr(9,1) : Iso.substr(8,2)) + " ") +
	       (ShowYear ? Month : Month.substr(0,3));
}
} // namespace Veloverse::Charts
